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

