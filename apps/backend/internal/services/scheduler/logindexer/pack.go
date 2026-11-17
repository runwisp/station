package logindexer

import (
	"bytes"
	"cmp"
	"context"
	"io"
	"slices"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/runwisp/station-backend/internal/logindex"
	"github.com/runwisp/station-backend/internal/logobject"
)

// pass packs the org's staged entries that are due, merges every finished
// day stored as more than one shard, merges the smallest of today's shards
// once there are maxOpenShards, and with repack rewrites the shards down to
// three quarters live. A day is due once packAt entries are staged for it,
// or once it is over.
//
// The repack check counts the live rows of every shard of the org, an
// index-only scan over all its entries (a million rows at a million runs a
// month), so only scans make it: a purge asks for one (Check), and Load
// runs one at boot. A landing's pass skips it.
func (x *Indexer) pass(ctx context.Context, repo Repo, org string, repack bool) error {
	today := utcDay(x.d.Clock.Now())
	days, err := repo.StagedLogIndexDays(ctx)
	if err != nil {
		return err
	}
	for day, n := range days {
		for n >= packAt || (n > 0 && day.Before(today)) {
			k, err := x.packDay(ctx, repo, org, day)
			if err != nil {
				return err
			}
			if k == 0 {
				break // another pass packed them
			}
			n -= k
		}
	}
	merge, err := repo.LogIndexDaysToMerge(ctx, today)
	if err != nil {
		return err
	}
	for _, day := range merge {
		shards, err := repo.LogIndexShardsOfDay(ctx, day)
		if err != nil {
			return err
		}
		if len(shards) > 1 {
			if err := x.rewrite(ctx, repo, org, day, shards); err != nil {
				return err
			}
		}
	}
	open, err := repo.LogIndexShardsOfDay(ctx, today)
	if err != nil {
		return err
	}
	if len(open) >= maxOpenShards {
		// The smallest by entries: mostly runs too big to stage, stored
		// alone as they land, so few entry rows are repointed.
		slices.SortFunc(open, func(a, b logindex.Shard) int {
			return cmp.Or(cmp.Compare(a.Entries, b.Entries), cmp.Compare(a.Bytes, b.Bytes))
		})
		if err := x.rewrite(ctx, repo, org, today, open[:maxOpenShards]); err != nil {
			return err
		}
	}
	if !repack {
		return nil
	}
	shards, err := repo.LogIndexShardsToRepack(ctx)
	if err != nil {
		return err
	}
	for _, s := range shards {
		if err := x.rewrite(ctx, repo, org, s.Day, []logindex.Shard{s}); err != nil {
			return err
		}
	}
	return nil
}

// packDay packs up to packAt of the entries staged for day into one shard
// and returns how many it packed: 0 when another pass claimed them first.
func (x *Indexer) packDay(ctx context.Context, repo Repo, org string, day time.Time) (int, error) {
	ids, staged, err := repo.StagedLogIndexEntries(ctx, day, packAt)
	if err != nil || len(ids) == 0 {
		return 0, err
	}
	srcs := make([]logindex.ShardSource, len(staged))
	for i, b := range staged {
		srcs[i] = logindex.ShardSource{R: bytes.NewReader(b), Size: int64(len(b))}
	}
	m, err := x.d.Index.Merge(ctx, srcs, func(string) bool { return true })
	if err != nil {
		return 0, err
	}
	s := newShard(org, day, m.Entries, m.Size)
	if err := x.put(ctx, s, m); err != nil {
		return 0, err
	}
	ok, err := repo.AddLogIndexShard(ctx, s, ids)
	if !ok {
		x.deleteBlobs(ctx, org, s.Key)
		return 0, err
	}
	return len(ids), nil
}

// putShard stores data as a new shard of day and moves the entries of ids
// into it. false when they were claimed first; the blob is deleted again.
func (x *Indexer) putShard(ctx context.Context, repo Repo, org string, day time.Time, data []byte, ids []string) (bool, error) {
	s := newShard(org, day, len(ids), int64(len(data)))
	if err := x.d.Store.Put(ctx, s.Key, bytes.NewReader(data), s.Bytes); err != nil {
		return false, err
	}
	ok, err := repo.AddLogIndexShard(ctx, s, ids)
	if !ok {
		x.deleteBlobs(ctx, org, s.Key)
	}
	return ok, err
}

// put stores a merged shard as s, streaming it from the merge.
func (x *Indexer) put(ctx context.Context, s logindex.Shard, m logindex.Merged) error {
	pr, pw := io.Pipe()
	go func() { pw.CloseWithError(m.Write(pw)) }()
	err := x.d.Store.Put(ctx, s.Key, pr, s.Bytes)
	pr.CloseWithError(err) // stops the merge if Put gave up early
	return err
}

// rewrite replaces shards, all of day, with one shard of their entries whose
// rows still name them (none when no row does), then deletes the old blobs:
// the entries dropped are those whose runs were deleted. A merge and a
// repack are both this. The merge streams: it holds the shards' directories
// and records, and a window of their rows.
func (x *Indexer) rewrite(ctx context.Context, repo Repo, org string, day time.Time, shards []logindex.Shard) error {
	ids := make([]string, len(shards))
	keys := make([]string, len(shards))
	srcs := make([]logindex.ShardSource, len(shards))
	for i, s := range shards {
		ids[i], keys[i] = s.ID, s.Key
		srcs[i] = logindex.Source(ctx, x.d.Store, s)
	}
	liveIDs, err := repo.LiveLogIndexEntries(ctx, ids)
	if err != nil {
		return err
	}
	live := make(map[string]bool, len(liveIDs))
	for _, id := range liveIDs {
		live[id] = true
	}
	m, err := x.d.Index.Merge(ctx, srcs, func(run string) bool { return live[run] })
	if err != nil {
		return err
	}
	var next *logindex.Shard
	if m.Entries > 0 {
		s := newShard(org, day, m.Entries, m.Size)
		if err := x.put(ctx, s, m); err != nil {
			return err
		}
		next = &s
	}
	ok, err := repo.ReplaceLogIndexShards(ctx, ids, next)
	if !ok {
		if next != nil {
			x.deleteBlobs(ctx, org, next.Key)
		}
		return err
	}
	x.deleteBlobs(ctx, org, keys...)
	return nil
}

// deleteBlobs deletes shard blobs no row points to. Best-effort: a failure
// leaves an orphan blob, which only the org's deletion removes.
func (x *Indexer) deleteBlobs(ctx context.Context, org string, keys ...string) {
	if err := x.d.Store.DeleteBatch(ctx, keys); err != nil {
		x.d.Logger.Warn("logindexer: delete shard blobs", "orgId", org, "count", len(keys), "err", err)
	}
}

// newShard names a new shard of org's runs that ended on day.
func newShard(org string, day time.Time, entries int, size int64) logindex.Shard {
	id := ulid.Make().String()
	return logindex.Shard{ID: id, Day: day, Key: logobject.IndexKey(org, day, id), Entries: entries, Bytes: size}
}
