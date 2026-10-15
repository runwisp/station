package orgsqlc

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/db/dbtest"
	"github.com/runwisp/station-backend/internal/services/scheduler/offlinebackoff"
)

// insertPending writes a minimal pending execution straight to the table
// (bypassing the repo) so the guard test can stage rows at arbitrary
// dispatch_attempts. dispatchAfter == nil stores SQL NULL.
func insertPending(t *testing.T, db *sql.DB, id, runnerID string, attempts int, dispatchAfter *int64, now int64) {
	t.Helper()
	dbtest.InsertExecution(t, db, map[string]any{
		"id": id, "task_id": "task1", "runner_id": runnerID, "status": "pending", "triggered_by": "schedule",
		"dispatch_attempts": int64(attempts), "dispatch_after": dispatchAfter, "updated_at": now,
	})
}

// TestDeferOfflinePendingByRunner_MatchesGoLadder pins the SQL CASE ladder in
// DeferOfflinePendingByRunner to offlinebackoff.NextDispatchAt: the bulk
// offline-defer UPDATE recomputes dispatch_after entirely in SQL, so if the Go
// ladder ever changes (or the SQL drifts from it) the two would silently
// disagree. Seeding one due row per attempt 0..6 and asserting each resulting
// dispatch_after equals the Go computation makes that drift a test failure.
func TestDeferOfflinePendingByRunner_MatchesGoLadder(t *testing.T) {
	db := openOrgSchemaDB(t)
	q := New(db)
	ctx := context.Background()

	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	nowMs := now.UnixMilli()
	due := nowMs - 1000 // strictly in the past → due

	// One due row per attempt 0..6 (covers the ladder + its 24h clamp tail).
	for a := 0; a <= 6; a++ {
		d := due
		insertPending(t, db, ladderID(a), "r1", a, &d, nowMs)
	}
	// A NULL dispatch_after row is due too (fresh pending) and must defer from
	// the attempt-0 rung.
	insertPending(t, db, "null0", "r1", 0, nil, nowMs)
	// Exhausted row (>= MaxAttempts): the guard must leave it for the reap path.
	insertPending(t, db, "exhausted", "r1", offlinebackoff.MaxAttempts, &due, nowMs)
	// Different runner: must be out of scope.
	insertPending(t, db, "other", "r2", 0, &due, nowMs)
	// Not-due row (dispatch_after in the future): must be skipped this cycle.
	future := nowMs + 3_600_000
	insertPending(t, db, "future", "r1", 2, &future, nowMs)

	rows, err := q.DeferOfflinePendingByRunner(ctx, DeferOfflinePendingByRunnerParams{
		OrgID:       dbtest.OrgID,
		Now:         nowMs,
		RunnerID:    "r1",
		MaxAttempts: int64(offlinebackoff.MaxAttempts),
	})
	if err != nil {
		t.Fatalf("DeferOfflinePendingByRunner: %v", err)
	}
	// 7 due ladder rows + the NULL row = 8 deferred; exhausted/other/future excluded.
	if rows != 8 {
		t.Fatalf("deferred rows = %d, want 8", rows)
	}

	// Each ladder row's new dispatch_after must equal the Go ladder, and its
	// attempt count must have bumped by exactly one.
	for a := 0; a <= 6; a++ {
		got := readExec(t, db, ladderID(a))
		wantAfter := offlinebackoff.NextDispatchAt(a, now).UnixMilli()
		if got.DispatchAfter == nil || *got.DispatchAfter != wantAfter {
			t.Errorf("attempt %d: dispatch_after = %v, want %d (Go ladder)", a, ptrVal(got.DispatchAfter), wantAfter)
		}
		if got.DispatchAttempts != int64(a+1) {
			t.Errorf("attempt %d: dispatch_attempts = %d, want %d", a, got.DispatchAttempts, a+1)
		}
	}

	// NULL row defers from rung 0.
	gotNull := readExec(t, db, "null0")
	if want := offlinebackoff.NextDispatchAt(0, now).UnixMilli(); gotNull.DispatchAfter == nil || *gotNull.DispatchAfter != want {
		t.Errorf("null row dispatch_after = %v, want %d", ptrVal(gotNull.DispatchAfter), want)
	}
	if gotNull.DispatchAttempts != 1 {
		t.Errorf("null row dispatch_attempts = %d, want 1", gotNull.DispatchAttempts)
	}

	// Exhausted row untouched (left for the reap path).
	gotExhausted := readExec(t, db, "exhausted")
	if gotExhausted.DispatchAttempts != int64(offlinebackoff.MaxAttempts) {
		t.Errorf("exhausted row attempts = %d, want %d (untouched)", gotExhausted.DispatchAttempts, offlinebackoff.MaxAttempts)
	}
	if gotExhausted.DispatchAfter == nil || *gotExhausted.DispatchAfter != due {
		t.Errorf("exhausted row dispatch_after = %v, want %d (untouched)", ptrVal(gotExhausted.DispatchAfter), due)
	}

	// Other runner untouched (runner-scoped).
	if other := readExec(t, db, "other"); other.DispatchAttempts != 0 {
		t.Errorf("other-runner row attempts = %d, want 0 (out of scope)", other.DispatchAttempts)
	}
	// Not-due row untouched.
	if fut := readExec(t, db, "future"); fut.DispatchAttempts != 2 {
		t.Errorf("not-due row attempts = %d, want 2 (skipped this cycle)", fut.DispatchAttempts)
	}
}

func ladderID(a int) string { return "ladder" + string(rune('0'+a)) }

func readExec(t *testing.T, db *sql.DB, id string) Execution {
	t.Helper()
	e, err := New(db).GetExecutionByID(context.Background(), GetExecutionByIDParams{OrgID: dbtest.OrgID, ID: id})
	if err != nil {
		t.Fatalf("read %s: %v", id, err)
	}
	return e
}

func ptrVal(p *int64) any {
	if p == nil {
		return "<nil>"
	}
	return *p
}
