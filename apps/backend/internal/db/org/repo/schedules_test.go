package orgrepo

import (
	"context"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/db/dbtest"
	"github.com/runwisp/station-backend/internal/domain"
)

// TestDeleteScheduleKeepsExecutions pins that removing a schedule keeps every
// run it ever fired: were schedule_id ON DELETE CASCADE, they would all go
// with it.
func TestDeleteScheduleKeepsExecutions(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	dbtest.EnsureTask(t, r.db, "t1", "r1")

	if _, err := r.InsertSchedule(ctx, domain.Schedule{ID: "s1", TaskID: "t1", Cron: "* * * * *", Timezone: "UTC", Enabled: true, UpdatedAt: time.UnixMilli(1000)}); err != nil {
		t.Fatalf("insert schedule: %v", err)
	}
	seedExec(t, r, "e1", "ok", 1000, nil)
	if _, err := r.db.ExecContext(ctx, `UPDATE executions SET schedule_id = 's1' WHERE id = 'e1'`); err != nil {
		t.Fatalf("link execution: %v", err)
	}

	if err := r.DeleteSchedule(ctx, "s1"); err != nil {
		t.Fatalf("DeleteSchedule: %v", err)
	}
	var n int
	var scheduleID *string
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*), MAX(schedule_id) FROM executions`).Scan(&n, &scheduleID); err != nil {
		t.Fatalf("count executions: %v", err)
	}
	if n != 1 || scheduleID != nil {
		t.Fatalf("executions = %d, schedule_id = %v; want the run kept and detached", n, scheduleID)
	}
}

// TestNextRunByTaskCronMatchesSoonest: the cron must come from the schedule
// holding the soonest next_run_at, skipping disabled ones.
func TestNextRunByTaskCronMatchesSoonest(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	at := func(ms int64) *time.Time { v := time.UnixMilli(ms); return &v }
	dbtest.EnsureTask(t, r.db, "t1", "r1")
	for _, s := range []domain.Schedule{
		{ID: "hourly", Cron: "0 * * * *", Enabled: true, NextRunAt: at(3000)},
		{ID: "soonest", Cron: "*/5 * * * *", Enabled: true, NextRunAt: at(1000)},
		{ID: "disabled", Cron: "0 0 * * *", Enabled: false, NextRunAt: at(500)},
	} {
		s.TaskID, s.Timezone, s.UpdatedAt = "t1", "UTC", time.UnixMilli(1)
		if _, err := r.InsertSchedule(ctx, s); err != nil {
			t.Fatalf("insert %s: %v", s.ID, err)
		}
	}
	got, err := r.NextRunByTask(ctx, []string{"t1"})
	if err != nil {
		t.Fatalf("NextRunByTask: %v", err)
	}
	if nr := got["t1"]; nr.Cron != "*/5 * * * *" || nr.At.UnixMilli() != 1000 {
		t.Fatalf("t1 = %+v; want the soonest cron at 1000", nr)
	}

	// A disabled task never fires, so it has no next run.
	if _, err := r.db.ExecContext(ctx, `UPDATE tasks SET enabled = 0 WHERE id = 't1'`); err != nil {
		t.Fatalf("disable task: %v", err)
	}
	if got, err := r.NextRunByTask(ctx, []string{"t1"}); err != nil || len(got) != 0 {
		t.Fatalf("NextRunByTask with the task disabled = %v, %v; want none", got, err)
	}
}
