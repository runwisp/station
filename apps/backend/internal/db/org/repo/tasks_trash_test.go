package orgrepo

import (
	"context"
	"testing"

	"github.com/runwisp/station-backend/internal/db/dbtest"
)

// A trashed task past the cutoff is listed with its runs' archives and
// purged with them; one trashed later survives, and its deleted_at is the
// org's purge wake candidate when it is the oldest trashed row.
func TestTrashedTaskPurge(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	logPath := "org/old/run.log"
	seedTerminalExec(t, r, "run-old", "old", nil, &logPath)
	dbtest.EnsureTask(t, r.db, "new", "r1")
	for id, at := range map[string]int64{"old": 1000, "new": 5000} {
		if _, err := r.db.ExecContext(ctx, `UPDATE tasks SET deleted_at = $1 WHERE org_id = $2 AND id = $3`, at, dbtest.OrgID, id); err != nil {
			t.Fatal(err)
		}
	}

	c, err := r.WakeCandidates(ctx)
	if err != nil || c.OldestDeletedAt == nil || c.OldestDeletedAt.UnixMilli() != 1000 {
		t.Fatalf("OldestDeletedAt = %v (%v), want 1000ms", c.OldestDeletedAt, err)
	}

	ids, paths, err := r.ListExpiredTrashedTasks(ctx, 2000, 10)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, ids, []string{"old"})
	eq(t, paths, []string{logPath})
	if err := r.HardDeleteTrashedTasks(ctx, []string{"old", "new"}, 2000); err != nil {
		t.Fatal(err)
	}
	if _, err := r.GetTaskByID(ctx, "old"); err == nil {
		t.Error("old task survived the purge")
	}
	if _, err := r.GetExecutionByID(ctx, "run-old"); err == nil {
		t.Error("old task's run survived the purge")
	}
	if got, err := r.GetTaskByID(ctx, "new"); err != nil || got.DeletedAt == nil {
		t.Errorf("new task = %+v, %v; want kept in the trash", got, err)
	}
}
