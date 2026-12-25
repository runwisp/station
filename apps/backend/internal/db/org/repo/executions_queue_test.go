package orgrepo

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/db/dbtest"
	"github.com/runwisp/station-backend/internal/domain"
)

// TestQueueDeferAndRewind pins the queue SQL: DeferQueuePending stamps
// queued_at only once, and RewindQueuedByRunner touches only that runner's
// queued pending rows (never offline-deferred ones, which would then burn a
// dispatch attempt on a dead runner).
func TestQueueDeferAndRewind(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	for _, row := range []struct{ id, runner string }{{"q1", "r1"}, {"off", "r1"}, {"q2", "r2"}} {
		dbtest.InsertExecution(t, r.db, map[string]any{
			"id": row.id, "task_id": "task1", "runner_id": row.runner, "status": "pending",
			"dispatch_after": int64(0), "created_at": int64(0),
		})
	}
	at := func(ms int64) time.Time { return time.UnixMilli(ms) }

	if err := r.DeferQueuePending(ctx, "q1", at(61_000), at(1_000)); err != nil {
		t.Fatal(err)
	}
	if err := r.DeferQueuePending(ctx, "q1", at(122_000), at(62_000)); err != nil {
		t.Fatal(err)
	}
	if err := r.DeferQueuePending(ctx, "q2", at(61_000), at(1_000)); err != nil {
		t.Fatal(err)
	}
	if err := r.IncrementDispatchAttempts(ctx, "off", at(300_000), at(1_000)); err != nil {
		t.Fatal(err)
	}
	q1, err := r.GetExecutionByID(ctx, "q1")
	if err != nil {
		t.Fatal(err)
	}
	if q1.QueuedAt == nil || q1.QueuedAt.UnixMilli() != 1_000 {
		t.Fatalf("q1 queued_at = %v, want first deferral 1000", q1.QueuedAt)
	}

	if err := r.RewindQueuedByRunner(ctx, "r1", at(70_000)); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]int64{"q1": 70_000, "off": 300_000, "q2": 61_000} {
		e, err := r.GetExecutionByID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if got := e.DispatchAfter.UnixMilli(); got != want {
			t.Errorf("%s dispatch_after = %d, want %d", id, got, want)
		}
	}
}

// TestMarkPendingTerminal_OnlyEndsPendingRows pins the status guard: a skip
// racing a dispatch must leave the claimed row alone (rows == 0) instead of
// ending a run that holds a concurrency slot.
func TestMarkPendingTerminal_OnlyEndsPendingRows(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	for _, row := range []struct{ id, status string }{{"p", "pending"}, {"d", "dispatched"}} {
		dbtest.InsertExecution(t, r.db, map[string]any{
			"id": row.id, "task_id": "task1", "runner_id": "r1", "status": row.status, "created_at": int64(0),
		})
	}
	at := time.UnixMilli(5_000)
	for id, want := range map[string]int64{"p": 1, "d": 0} {
		rows, err := r.MarkPendingTerminal(ctx, id, domain.ExecutionStatusSkip, domain.EndReasonQueueLimit, at, at)
		if err != nil || rows != want {
			t.Fatalf("%s: rows=%d err=%v, want rows=%d", id, rows, err, want)
		}
	}
	d, err := r.GetExecutionByID(ctx, "d")
	if err != nil {
		t.Fatal(err)
	}
	if d.Status != domain.ExecutionStatusDispatched || d.EndReason != nil || d.FinishedAt != nil {
		t.Fatalf("dispatched row touched: %+v", d)
	}
	p, err := r.GetExecutionByID(ctx, "p")
	if err != nil {
		t.Fatal(err)
	}
	if p.Status != domain.ExecutionStatusSkip || p.EndReason == nil || *p.EndReason != domain.EndReasonQueueLimit {
		t.Fatalf("pending row not skipped: %+v", p)
	}
}

// TestAckAndRunningScopedToRunner pins the runner guard on the daemon-driven
// transitions: another runner's ack or running frame moves nothing, the
// owner's (or an unscoped one) does.
func TestAckAndRunningScopedToRunner(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	dbtest.InsertExecution(t, r.db, map[string]any{
		"id": "e1", "task_id": "task1", "runner_id": "r1", "status": "dispatched", "created_at": int64(0),
	})
	now := time.UnixMilli(1_000)
	for _, step := range []struct {
		name string
		run  func(runnerID string) (int64, error)
	}{
		{"ack", func(rid string) (int64, error) { return r.MarkExecutionAcked(ctx, "e1", rid, now, now) }},
		{"running", func(rid string) (int64, error) {
			won, _, err := r.MarkExecutionRunning(ctx, "e1", rid, now, now, now)
			if won {
				return 1, err
			}
			return 0, err
		}},
	} {
		if n, err := step.run("r2"); err != nil || n != 0 {
			t.Fatalf("%s from another runner: rows=%d err=%v, want 0", step.name, n, err)
		}
		if n, err := step.run("r1"); err != nil || n != 1 {
			t.Fatalf("%s from the owner: rows=%d err=%v, want 1", step.name, n, err)
		}
	}
	dbtest.InsertExecution(t, r.db, map[string]any{
		"id": "e2", "task_id": "task1", "runner_id": "r1", "status": "dispatched", "created_at": int64(0),
	})
	if won, _, err := r.MarkExecutionRunning(ctx, "e2", "", now, now, now); err != nil || !won {
		t.Fatalf("unscoped running: won=%v err=%v, want true", won, err)
	}
}

// A reconnect rewinds only offline deferrals (and resets their attempts); a
// row waiting out a retry backoff keeps its time.
func TestResetPendingDispatchAfter_SkipsRetryBackoff(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	for _, row := range []struct {
		id       string
		attempts int64
	}{{"offline", 3}, {"retry", 0}} {
		dbtest.InsertExecution(t, r.db, map[string]any{
			"id": row.id, "status": "pending", "dispatch_after": int64(600_000),
			"dispatch_attempts": row.attempts, "created_at": int64(0),
		})
	}
	if err := r.ResetPendingDispatchAfter(ctx, "r1", time.UnixMilli(1_000)); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]struct{ after, attempts int64 }{
		"offline": {1_000, 0},
		"retry":   {600_000, 0},
	} {
		e, err := r.GetExecutionByID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if got := e.DispatchAfter.UnixMilli(); got != want.after || int64(e.DispatchAttempts) != want.attempts {
			t.Errorf("%s dispatch_after=%d attempts=%d, want %d/%d", id, got, e.DispatchAttempts, want.after, want.attempts)
		}
	}
}

// TestPendingOfDisabledRunnerWaits pins the pause of a disabled runner: its
// pending rows are neither listed for dispatch nor a wake candidate, and are
// back as soon as the runner is enabled again.
func TestPendingOfDisabledRunnerWaits(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	for _, row := range []struct{ id, runner string }{{"on", "r1"}, {"off", "r2"}} {
		dbtest.InsertExecution(t, r.db, map[string]any{
			"id": row.id, "task_id": "task-" + row.runner, "runner_id": row.runner, "status": "pending",
			"dispatch_after": map[string]int64{"r1": 5_000, "r2": 1_000}[row.runner], "created_at": int64(0),
		})
	}
	setEnabled := func(enabled int) {
		if _, err := r.db.ExecContext(ctx, `UPDATE runners SET enabled = $1 WHERE org_id = $2 AND id = 'r2'`, enabled, dbtest.OrgID); err != nil {
			t.Fatal(err)
		}
	}
	check := func(wantIDs []string, wantWake int64) {
		t.Helper()
		got, err := r.ListPendingDue(ctx, time.UnixMilli(10_000), 10)
		if err != nil {
			t.Fatal(err)
		}
		eq(t, ids(got), wantIDs)
		c, err := r.WakeCandidates(ctx)
		if err != nil || c.DispatchAfter == nil || c.DispatchAfter.UnixMilli() != wantWake {
			t.Fatalf("wake dispatch_after = %v, %v; want %d", c.DispatchAfter, err, wantWake)
		}
	}
	setEnabled(0)
	check([]string{"on"}, 5_000)
	setEnabled(1)
	check([]string{"off", "on"}, 1_000)
}

// QueueCounts leaves retries out of the queue and counts every active run
// toward the runner's slots, and only the task's own toward the task's.
func TestQueueCounts(t *testing.T) {
	r := openOrgSchemaRepo(t)
	for _, row := range []map[string]any{
		{"id": "p1", "status": "pending"},
		{"id": "p2", "status": "pending", "retry_of_execution_id": "p1"},
		{"id": "a1", "status": "running"},
		{"id": "a2", "status": "stopping"},
		{"id": "done", "status": "ok"},
		{"id": "other1", "task_id": "t2", "status": "dispatched"},
		{"id": "other2", "task_id": "t2", "status": "pending"},
	} {
		dbtest.InsertExecution(t, r.db, row)
	}
	want := domain.QueueCounts{Waiting: 1, TaskActive: 2, RunnerActive: 3}
	if got, err := r.QueueCounts(context.Background(), "r1", "t1"); err != nil || got != want {
		t.Fatalf("QueueCounts = %+v, %v, want %+v", got, err, want)
	}
	if _, err := r.db.ExecContext(context.Background(), `UPDATE runners SET concurrency_limit = 4 WHERE id = 'r1'`); err != nil {
		t.Fatal(err)
	}
	want.RunnerLimit = 4
	if got, err := r.QueueCounts(context.Background(), "r1", "t1"); err != nil || got != want {
		t.Fatalf("QueueCounts with a limit = %+v, %v, want %+v", got, err, want)
	}
}

func TestExecutionIDByIdempotencyKey(t *testing.T) {
	r := openOrgSchemaRepo(t)
	dbtest.InsertExecution(t, r.db, map[string]any{"id": "e1", "status": "ok", "idempotency_key": "k"})
	if id, err := r.ExecutionIDByIdempotencyKey(context.Background(), "t1", "k"); err != nil || id != "e1" {
		t.Fatalf("got %q, %v, want e1", id, err)
	}
	// Keys belong to one task.
	if _, err := r.ExecutionIDByIdempotencyKey(context.Background(), "t2", "k"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("another task's key: %v, want ErrNotFound", err)
	}
}
