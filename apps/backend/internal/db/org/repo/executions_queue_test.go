package orgrepo

import (
	"context"
	"testing"
	"time"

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

