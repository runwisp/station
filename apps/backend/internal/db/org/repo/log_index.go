package orgrepo

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	orgsqlc "github.com/runwisp/station-backend/internal/db/org/sqlc"
	"github.com/runwisp/station-backend/internal/logindex"
	"github.com/runwisp/station-backend/internal/platform/ptr"
)

// The log index tables (024_log_index.sql). A run's row is inserted with its
// archive (AttachExecutionLogArchive), staged once its sketch is built, and
// packed into a shard with the org's other staged entries.

// errLostClaim rolls back a shard swap whose rows another pass (or a purge)
// changed since the caller read them.
var errLostClaim = errors.New("orgrepo: log index rows changed")

// idsJSON encodes ids as the JSON array the *_json query arguments take.
func idsJSON(ids []string) string {
	b, _ := json.Marshal(ptr.OrEmpty(ids)) // a []string always encodes
	return string(b)
}

// ListPendingLogIndexEntries returns up to limit runs whose sketch is still to
// be built.
func (r *Repo) ListPendingLogIndexEntries(ctx context.Context, limit int) ([]string, error) {
	return r.q.ListPendingLogIndexEntries(ctx, orgsqlc.ListPendingLogIndexEntriesParams{OrgID: r.orgID, Limit: int32(limit)})
}

// PendingLogIndexEntry returns what a pending run's index entry records about
// it: everything but its blocks and sketch. core.ErrNotFound when the run is
// not pending (built already, or gone).
func (r *Repo) PendingLogIndexEntry(ctx context.Context, executionID string) (logindex.Entry, error) {
	row, err := r.q.GetPendingLogIndexEntry(ctx, orgsqlc.GetPendingLogIndexEntryParams{OrgID: r.orgID, ExecutionID: executionID})
	if err != nil {
		return logindex.Entry{}, mapNotFound(err)
	}
	return logindex.Entry{
		RunID: executionID, TaskID: row.TaskID, RunnerID: row.RunnerID,
		Started: row.StartedAt, Ended: row.FinishedAt, Key: row.LogPath,
	}, nil
}

// StageLogIndexEntry stores a pending run's entry, packed as a one-entry
// shard, with the UTC day it ended. false when the run is no longer pending.
func (r *Repo) StageLogIndexEntry(ctx context.Context, executionID string, day time.Time, staged []byte) (bool, error) {
	n, err := r.q.StageLogIndexEntry(ctx, orgsqlc.StageLogIndexEntryParams{
		OrgID: r.orgID, ExecutionID: executionID, Staged: staged, BucketDay: sql.NullTime{Time: day, Valid: true},
	})
	return n > 0, err
}

// DeleteLogIndexEntry drops a run's index row, for a run that won't be indexed.
func (r *Repo) DeleteLogIndexEntry(ctx context.Context, executionID string) error {
	return r.q.DeleteLogIndexEntry(ctx, orgsqlc.DeleteLogIndexEntryParams{OrgID: r.orgID, ExecutionID: executionID})
}

// StagedLogIndexDays returns how many entries are staged for each day.
func (r *Repo) StagedLogIndexDays(ctx context.Context) (map[time.Time]int, error) {
	rows, err := r.q.CountStagedLogIndexDays(ctx, r.orgID)
	if err != nil {
		return nil, err
	}
	out := make(map[time.Time]int, len(rows))
	for _, row := range rows {
		out[row.BucketDay] = int(row.Staged)
	}
	return out, nil
}

// StagedLogIndexEntries returns up to limit entries staged for day: run ids
// and the one-entry shards staged for them.
func (r *Repo) StagedLogIndexEntries(ctx context.Context, day time.Time, limit int) (ids []string, staged [][]byte, err error) {
	rows, err := r.q.ListStagedLogIndexEntries(ctx, orgsqlc.ListStagedLogIndexEntriesParams{OrgID: r.orgID, BucketDay: sql.NullTime{Time: day, Valid: true}, Limit: int32(limit)})
	if err != nil {
		return nil, nil, err
	}
	for _, row := range rows {
		ids = append(ids, row.ExecutionID)
		staged = append(staged, row.Staged)
	}
	return ids, staged, nil
}

// AddLogIndexShard records a shard already in storage and moves the entries
// of ids into it, in one transaction. false, recording nothing, when any of
// them is no longer unpacked: another pass packed it or its run was deleted.
func (r *Repo) AddLogIndexShard(ctx context.Context, s logindex.Shard, ids []string) (bool, error) {
	err := r.RunInTx(ctx, func(tx *Repo) error {
		n, err := tx.q.MoveLogIndexEntriesToShard(ctx, orgsqlc.MoveLogIndexEntriesToShardParams{
			ShardID: s.ID, BucketDay: s.Day, OrgID: r.orgID, ExecutionIdsJson: idsJSON(ids),
		})
		if err != nil {
			return err
		}
		if n != int64(len(ids)) {
			return errLostClaim
		}
		return tx.insertLogIndexShard(ctx, s)
	})
	if errors.Is(err, errLostClaim) {
		return false, nil
	}
	return err == nil, err
}

func (r *Repo) insertLogIndexShard(ctx context.Context, s logindex.Shard) error {
	return r.q.InsertLogIndexShard(ctx, orgsqlc.InsertLogIndexShardParams{
		OrgID: r.orgID, ID: s.ID, BucketDay: s.Day, Key: s.Key, Entries: int32(s.Entries), Bytes: s.Bytes,
	})
}

// ReplaceLogIndexShards swaps the shards old for s (nil: none) and points
// their entries at it, in one transaction. false, changing nothing, when any
// of old is gone: another pass already rewrote it.
func (r *Repo) ReplaceLogIndexShards(ctx context.Context, old []string, s *logindex.Shard) (bool, error) {
	err := r.RunInTx(ctx, func(tx *Repo) error {
		n, err := tx.q.DeleteLogIndexShards(ctx, orgsqlc.DeleteLogIndexShardsParams{OrgID: r.orgID, IdsJson: idsJSON(old)})
		if err != nil {
			return err
		}
		if n != int64(len(old)) {
			return errLostClaim
		}
		if s == nil {
			return nil
		}
		if err := tx.insertLogIndexShard(ctx, *s); err != nil {
			return err
		}
		return tx.q.RepointLogIndexEntries(ctx, orgsqlc.RepointLogIndexEntriesParams{
			NewShardID: s.ID, OrgID: r.orgID, OldShardIdsJson: idsJSON(old),
		})
	})
	if errors.Is(err, errLostClaim) {
		return false, nil
	}
	return err == nil, err
}

// LogIndexDaysToMerge returns the days before day stored as more than one
// shard.
func (r *Repo) LogIndexDaysToMerge(ctx context.Context, before time.Time) ([]time.Time, error) {
	return r.q.ListLogIndexDaysToMerge(ctx, orgsqlc.ListLogIndexDaysToMergeParams{OrgID: r.orgID, BucketDay: before})
}

// LogIndexShardsOfDay returns the shards of day.
func (r *Repo) LogIndexShardsOfDay(ctx context.Context, day time.Time) ([]logindex.Shard, error) {
	rows, err := r.q.ListLogIndexShardsOfDay(ctx, orgsqlc.ListLogIndexShardsOfDayParams{OrgID: r.orgID, BucketDay: day})
	return mapRowsOK(rows, toLogIndexShard), err
}

// LogIndexShardsToRepack returns the shards down to three quarters live: the
// entry rows still naming a shard are its live entries, since they cascade
// with their runs on every delete path.
func (r *Repo) LogIndexShardsToRepack(ctx context.Context) ([]logindex.Shard, error) {
	rows, err := r.q.ListLogIndexShardsToRepack(ctx, r.orgID)
	return mapRowsOK(rows, toLogIndexShard), err
}

// LiveLogIndexEntries returns the runs whose entries the shards of shardIDs
// hold and whose rows still exist.
func (r *Repo) LiveLogIndexEntries(ctx context.Context, shardIDs []string) ([]string, error) {
	return r.q.ListLiveLogIndexEntries(ctx, orgsqlc.ListLiveLogIndexEntriesParams{OrgID: r.orgID, ShardIdsJson: idsJSON(shardIDs)})
}

// LogIndexForSearch returns what a search of the runs that ended from fromDay
// through toDay (UTC) reads: the shards of those days, and the staged entries
// (one-entry shards) of the same days. The staged entries are read first, so
// an entry packed between the two reads is listed twice rather than missed.
func (r *Repo) LogIndexForSearch(ctx context.Context, fromDay, toDay time.Time) ([]logindex.Shard, [][]byte, error) {
	staged, err := r.q.ListStagedLogIndexInRange(ctx, orgsqlc.ListStagedLogIndexInRangeParams{
		OrgID: r.orgID, FromDay: fromDay, ToDay: toDay,
	})
	if err != nil {
		return nil, nil, err
	}
	rows, err := r.q.ListLogIndexShardsInRange(ctx, orgsqlc.ListLogIndexShardsInRangeParams{OrgID: r.orgID, FromDay: fromDay, ToDay: toDay})
	if err != nil {
		return nil, nil, err
	}
	return mapRowsOK(rows, toLogIndexShard), staged, nil
}

func toLogIndexShard(row orgsqlc.LogIndexShard) logindex.Shard {
	return logindex.Shard{
		ID: row.ID, Day: row.BucketDay, Key: row.Key,
		Entries: int(row.Entries), Bytes: row.Bytes,
	}
}
