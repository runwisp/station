package orgrepo

import (
	"context"
	"testing"

	"github.com/runwisp/station-backend/internal/db/dbtest"
	"github.com/runwisp/station-backend/internal/domain"
)

// seedTerminalExec inserts a terminal ('ok') execution for taskID, optionally
// pre-stamped with deletedAt/logPath: used to exercise soft-delete-by-retention
// and the hard-delete sweep directly against the database.
func seedTerminalExec(t *testing.T, r *Repo, id, taskID string, deletedAt *int64, logPath *string) {
	t.Helper()
	dbtest.InsertExecution(t, r.db, map[string]any{
		"id": id, "task_id": taskID, "status": "ok", "finished_at": int64(1000), "log_path": logPath,
		"deleted_at": deletedAt, "updated_at": int64(1000), "created_at": int64(1000),
	})
}

func deletedAtOf(t *testing.T, r *Repo, id string) *int64 {
	t.Helper()
	var v *int64
	if err := r.db.QueryRowContext(context.Background(), `SELECT deleted_at FROM executions WHERE id = $1`, id).Scan(&v); err != nil {
		t.Fatalf("query deleted_at for %s: %v", id, err)
	}
	return v
}

// TestSoftDeleteByRetention_Idempotent proves the `deleted_at IS NULL` guard:
// a second pass over the same aged-out row must not re-stamp deleted_at, or
// the 7-day hard-delete clock would never expire.
func TestSoftDeleteByRetention_Idempotent(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	seedTerminalExec(t, r, "e1", "task1", nil, nil)
	seedTerminalExec(t, r, "e2", "task1", nil, nil) // keeper: retentionRuns=1 keeps the newest

	if err := r.SoftDeleteByRetention(ctx, "task1", 1, 0, 5000); err != nil {
		t.Fatalf("pass 1: %v", err)
	}
	got := deletedAtOf(t, r, "e1")
	if got == nil || *got != 5000 {
		t.Fatalf("pass 1: e1 deleted_at = %v, want 5000", got)
	}
	if keeper := deletedAtOf(t, r, "e2"); keeper != nil {
		t.Fatalf("pass 1: e2 (keeper) deleted_at = %v, want nil", keeper)
	}

	if err := r.SoftDeleteByRetention(ctx, "task1", 1, 0, 9999); err != nil {
		t.Fatalf("pass 2: %v", err)
	}
	if got := deletedAtOf(t, r, "e1"); got == nil || *got != 5000 {
		t.Fatalf("pass 2: e1 deleted_at = %v, want unchanged 5000 (guard against re-stamp)", got)
	}
}

// TestSoftDeleteByRetention_BoundedBatch pins the per-pass cap: a backlog far
// past keepN is evicted retentionBatch rows at a time, oldest first, so one
// run never pays for a task's whole history.
func TestSoftDeleteByRetention_BoundedBatch(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	ids := []string{"e0", "e1", "e2", "e3", "e4", "e5", "e6", "e7", "e8", "e9"}
	for _, id := range ids {
		seedTerminalExec(t, r, id, "task1", nil, nil)
	}

	if err := r.SoftDeleteByRetention(ctx, "task1", 1, 0, 5000); err != nil {
		t.Fatalf("SoftDeleteByRetention: %v", err)
	}
	for i, id := range ids {
		deleted := deletedAtOf(t, r, id) != nil
		if want := i < retentionBatch; deleted != want {
			t.Fatalf("%s: deleted = %v, want %v", id, deleted, want)
		}
	}
}

// TestSoftDeleteByRetention_AgeOnly pins interval-only retention (keepN 0):
// terminal rows finished before the threshold go, a newer one stays, and a
// pending row (the one just inserted, which has no finished_at) is never a
// candidate even though keepN 0 puts every task_counter in range.
func TestSoftDeleteByRetention_AgeOnly(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	seedTerminalExec(t, r, "old", "task1", nil, nil) // finished_at 1000
	dbtest.InsertExecution(t, r.db, map[string]any{
		"id": "fresh", "task_id": "task1", "status": "ok", "finished_at": int64(3000), "created_at": int64(3000),
	})
	dbtest.InsertExecution(t, r.db, map[string]any{
		"id": "new", "task_id": "task1", "status": "pending", "created_at": int64(4000),
	})

	if err := r.SoftDeleteByRetention(ctx, "task1", 0, 2000, 5000); err != nil {
		t.Fatalf("SoftDeleteByRetention: %v", err)
	}
	if got := deletedAtOf(t, r, "old"); got == nil || *got != 5000 {
		t.Fatalf("old: deleted_at = %v, want 5000", got)
	}
	for _, id := range []string{"fresh", "new"} {
		if got := deletedAtOf(t, r, id); got != nil {
			t.Fatalf("%s: deleted_at = %v, want nil", id, *got)
		}
	}
}

