package orgrepo

import (
	"context"
	"encoding/json"

	orgsqlc "github.com/runwisp/station-backend/internal/db/org/sqlc"
)

// SoftDeleteByRetention soft-deletes terminal executions for taskID that fall
// outside the retention window: older than the newest keepN (0 = no count
// limit) and, when ageThresholdMs is non-zero, finished before it (epoch-ms).
// Live rows (pending through stopping) are never eligible, so keepN 0 can't
// evict the row just inserted. nowMs stamps deleted_at/updated_at.
//
// Soft-deleted rows keep their log archive until the hard-delete sweep
// (ListExpiredSoftDeleted) reaps them, so there is no log_path return
// here.
func (r *Repo) SoftDeleteByRetention(
	ctx context.Context,
	taskID string,
	keepN int,
	ageThresholdMs, nowMs int64,
) error {
	_, err := r.q.SoftDeleteExecutionsByRetention(ctx, orgsqlc.SoftDeleteExecutionsByRetentionParams{
		OrgID:        r.orgID,
		Now:          nowMs,
		TaskID:       taskID,
		KeepN:        int64(keepN),
		AgeThreshold: ageThresholdMs,
		Batch:        retentionBatch,
	})
	return err
}

// retentionBatch caps the rows one retention pass evicts. Steady state evicts
// about one row per insert; the headroom drains a backlog a few rows per run,
// so per-run store writes stay flat however much history a task carries.
const retentionBatch = 4

// ListExpiredSoftDeleted returns up to limit soft-deleted rows (retention-
// evicted or user-trashed alike) whose deleted_at is older than cutoffMs,
// oldest first: their IDs, and the log_path of each that has one. The caller
// deletes the archives, then the rows (HardDeleteExecutionsByIDs).
func (r *Repo) ListExpiredSoftDeleted(ctx context.Context, cutoffMs int64, limit int) (ids, paths []string, err error) {
	rows, err := r.q.ListExpiredSoftDeleted(ctx, orgsqlc.ListExpiredSoftDeletedParams{
		OrgID: r.orgID, Cutoff: cutoffMs, Limit: int64(limit),
	})
	if err != nil {
		return nil, nil, err
	}
	for _, row := range rows {
		ids = append(ids, row.ID)
		if row.LogPath != nil {
			paths = append(paths, *row.LogPath)
		}
	}
	return ids, paths, nil
}

// HardDeleteExecutionsByIDs permanently deletes the listed soft-deleted rows
// still past cutoffMs (a row restored meanwhile survives); execution_events
// cascade-delete via the FK.
func (r *Repo) HardDeleteExecutionsByIDs(ctx context.Context, ids []string, cutoffMs int64) error {
	idsJSON, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	_, err = r.q.HardDeleteExecutionsByIDs(ctx, orgsqlc.HardDeleteExecutionsByIDsParams{
		OrgID: r.orgID, IdsJson: string(idsJSON), Cutoff: cutoffMs,
	})
	return err
}

// ListLogPathsByRunner returns the archive paths of a runner's executions, to
// purge before deleting the runner cascades those rows away.
func (r *Repo) ListLogPathsByRunner(ctx context.Context, runnerID string) ([]string, error) {
	rows, err := r.q.ListLogPathsByRunner(ctx, orgsqlc.ListLogPathsByRunnerParams{OrgID: r.orgID, RunnerID: runnerID})
	return logPaths(rows), err
}

// ListLogPathsByTask is ListLogPathsByRunner for a task.
func (r *Repo) ListLogPathsByTask(ctx context.Context, taskID string) ([]string, error) {
	rows, err := r.q.ListLogPathsByTask(ctx, orgsqlc.ListLogPathsByTaskParams{OrgID: r.orgID, TaskID: taskID})
	return logPaths(rows), err
}

func logPaths(rows []*string) []string {
	out := make([]string, 0, len(rows))
	for _, p := range rows {
		if p != nil && *p != "" {
			out = append(out, *p)
		}
	}
	return out
}
