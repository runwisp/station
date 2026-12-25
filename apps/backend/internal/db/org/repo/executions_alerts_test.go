package orgrepo

import (
	"context"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/db/dbtest"
	"github.com/runwisp/station-backend/internal/domain"
)

// alertAt reads the run's armed alert in ms, 0 when none is.
func alertAt(t *testing.T, r *Repo, id string) int64 {
	t.Helper()
	e, err := r.GetExecutionByID(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if e.AlertAt == nil {
		return 0
	}
	return e.AlertAt.UnixMilli()
}

// A due alert is claimed once, from active runs only; a disabled runner's
// waiting runs are paused and keep theirs.
func TestClaimDueAlerts(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	for _, e := range []struct {
		id, runner, status string
		at                 any
	}{
		{"late", "r1", "pending", int64(100)},
		{"sent", "r1", "dispatched", int64(200)},
		{"long", "r1", "running", int64(300)},
		{"future", "r1", "running", int64(5000)},
		{"quiet", "r1", "running", nil},
		{"ended", "r1", "ok", int64(50)},
		{"stopping", "r1", "stopping", int64(50)},
		{"paused", "r2", "pending", int64(50)},
	} {
		dbtest.InsertExecution(t, r.db, map[string]any{
			"id": e.id, "task_id": "task1", "runner_id": e.runner, "status": e.status, "alert_at": e.at,
			"dispatch_after": int64(9_000), "created_at": int64(1), "updated_at": int64(1),
		})
	}
	if _, err := r.db.ExecContext(ctx, `UPDATE runners SET enabled = 0 WHERE org_id = $1 AND id = 'r2'`, r.orgID); err != nil {
		t.Fatal(err)
	}
	if c, err := r.WakeCandidates(ctx); err != nil || c.AlertAt == nil || c.AlertAt.UnixMilli() != 100 {
		t.Fatalf("wake candidate = %v, %v; want 100", c.AlertAt, err)
	}
	got, err := r.ClaimDueAlerts(ctx, time.UnixMilli(1000), 10)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, e := range got {
		ids[e.ID] = true
	}
	if len(got) != 3 || !ids["late"] || !ids["sent"] || !ids["long"] {
		t.Fatalf("claimed %v, want late, sent, long", ids)
	}
	if again, err := r.ClaimDueAlerts(ctx, time.UnixMilli(1000), 10); err != nil || len(again) != 0 {
		t.Fatalf("second claim = %d rows, %v; want none", len(again), err)
	}
	if c, err := r.WakeCandidates(ctx); err != nil || c.AlertAt == nil || c.AlertAt.UnixMilli() != 5000 {
		t.Fatalf("wake candidate after = %v, %v; want 5000", c.AlertAt, err)
	}
}

// A starting run trades its late alert for the task's warn_after, unless the
// timeout ends it first or a service's daemon runs it.
func TestMarkExecutionRunning_ArmsWarnAfter(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	now := time.UnixMilli(1_000)
	// Creates task1, which every case updates before its own run.
	dbtest.InsertExecution(t, r.db, map[string]any{"id": "seed", "task_id": "task1", "runner_id": "r1", "status": "ok"})
	for name, tc := range map[string]struct {
		warn, timeout, instance any
		want                    int64
	}{
		"unset":                {nil, nil, nil, 0},
		"zero":                 {int64(0), nil, nil, 0},
		"no timeout":           {int64(500), nil, nil, 1_500},
		"timeout off":          {int64(500), int64(0), nil, 1_500},
		"before the timeout":   {int64(500), int64(501), nil, 1_500},
		"not past the timeout": {int64(500), int64(500), nil, 0},
		"service":              {int64(500), nil, int64(0), 0},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := r.db.ExecContext(ctx, `UPDATE tasks SET warn_after = $1, timeout = $2 WHERE org_id = $3 AND id = 'task1'`, tc.warn, tc.timeout, r.orgID); err != nil {
				t.Fatal(err)
			}
			dbtest.InsertExecution(t, r.db, map[string]any{
				"id": name, "task_id": "task1", "runner_id": "r1", "status": "dispatched", "alert_at": int64(7),
				"service_instance": tc.instance, "created_at": int64(1), "updated_at": int64(1),
			})
			won, armed, err := r.MarkExecutionRunning(ctx, name, "r1", now, now, now)
			if err != nil || !won || armed != (tc.want > 0) {
				t.Fatalf("won=%v armed=%v err=%v, want armed %v", won, armed, err, tc.want > 0)
			}
			if got := alertAt(t, r, name); got != tc.want {
				t.Errorf("alert_at = %d, want %d", got, tc.want)
			}
		})
	}
}

// A dispatch gives an alert about to go off a minute, so the daemon can report
// the start first, and re-arms none that already did.
func TestMarkExecutionDispatched_HoldsDueLateAlert(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	now := time.UnixMilli(100_000)
	for id, tc := range map[string]struct {
		at   any
		want int64
	}{
		"due": {int64(99_000), 160_000}, "later": {int64(900_000), 900_000}, "alerted": {nil, 0},
	} {
		dbtest.InsertExecution(t, r.db, map[string]any{
			"id": id, "task_id": "task1", "runner_id": "r1", "status": string(domain.ExecutionStatusPending), "alert_at": tc.at,
			"created_at": int64(1), "updated_at": int64(1),
		})
		if n, err := r.MarkExecutionDispatched(ctx, id, "c1", nil, nil, now, nil, nil, now); err != nil || n != 1 {
			t.Fatalf("%s: rows=%d err=%v", id, n, err)
		}
		if got := alertAt(t, r, id); got != tc.want {
			t.Errorf("%s: alert_at = %d, want %d", id, got, tc.want)
		}
	}
}
