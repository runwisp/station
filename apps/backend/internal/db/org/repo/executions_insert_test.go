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

func pendingExec(id, taskID string, idemKey *string) domain.Execution {
	return domain.Execution{
		ID:             id,
		TaskID:         taskID,
		RunnerID:       "r1",
		TriggeredBy:    domain.TriggerCodeSchedule,
		IdempotencyKey: idemKey,
		UpdatedAt:      time.UnixMilli(1000),
	}
}

// TestInsertExecutionPending_IdempotencyConflict pins the schedule-fire dedup
// on the partial uq_executions_idempotency: a repeated (task, key) maps to
// core.ErrConflict, while unkeyed rows and the same key on another task insert.
func TestInsertExecutionPending_IdempotencyConflict(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	key := "sched-1@1000"
	dbtest.EnsureTask(t, r.db, "t1", "r1")
	dbtest.EnsureTask(t, r.db, "t2", "r1")

	for _, e := range []domain.Execution{
		pendingExec("e1", "t1", &key),
		pendingExec("e2", "t1", nil),
		pendingExec("e3", "t1", nil),
		pendingExec("e4", "t2", &key),
	} {
		if _, err := r.InsertExecutionPending(ctx, e); err != nil {
			t.Fatalf("insert %s: %v", e.ID, err)
		}
	}
	_, err := r.InsertExecutionPending(ctx, pendingExec("e5", "t1", &key))
	if !errors.Is(err, core.ErrConflict) {
		t.Fatalf("duplicate key: err = %v, want core.ErrConflict", err)
	}
}

// TestInsertExecutionPending_AssignsTaskCounter: the insert numbers runs per
// task and RETURNING carries the number. A rejected insert (idempotency
// conflict) does not burn a number, and a missing task inserts nothing.
func TestInsertExecutionPending_AssignsTaskCounter(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	dbtest.EnsureTask(t, r.db, "t1", "r1")
	dbtest.EnsureTask(t, r.db, "t2", "r1")
	key := "k"
	if _, err := r.InsertExecutionPending(ctx, pendingExec("k1", "t2", &key)); err != nil {
		t.Fatal(err)
	}
	if _, err := r.InsertExecutionPending(ctx, pendingExec("k2", "t2", &key)); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("duplicate key: err = %v, want core.ErrConflict", err)
	}

	for _, c := range []struct {
		id, task string
		want     int64
	}{{"e1", "t1", 1}, {"e2", "t1", 2}, {"e3", "t2", 2}, {"e4", "t1", 3}} {
		got, err := r.InsertExecutionPending(ctx, pendingExec(c.id, c.task, nil))
		if err != nil {
			t.Fatalf("insert %s: %v", c.id, err)
		}
		if got.TaskCounter != c.want {
			t.Errorf("%s returned task_counter %d, want %d", c.id, got.TaskCounter, c.want)
		}
	}

	if _, err := r.InsertExecutionPending(ctx, pendingExec("e5", "missing", nil)); err == nil {
		t.Fatal("insert for a missing task succeeded")
	}
	if _, err := r.GetExecutionByID(ctx, "e5"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("e5 after a failed insert: err = %v, want core.ErrNotFound", err)
	}
}

// The manual-run user rides the insert; the stopping user is set once, only
// while the row is active.
func TestExecutionActorColumns(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	dbtest.EnsureTask(t, r.db, "t1", "r1")
	user := "u1"
	e := pendingExec("e1", "t1", nil)
	e.TriggeredByUserID = &user
	if _, err := r.InsertExecutionPending(ctx, e); err != nil {
		t.Fatal(err)
	}
	for _, stop := range []struct {
		user string
		want bool
	}{{"u1", true}, {"u2", false}} { // the first stop request wins
		if ok, err := r.SetExecutionStoppedBy(ctx, "e1", stop.user); err != nil || ok != stop.want {
			t.Fatalf("stop by %s: ok=%v err=%v, want %v", stop.user, ok, err, stop.want)
		}
	}
	got, err := r.GetExecutionByID(ctx, "e1")
	if err != nil || got.TriggeredByUserID == nil || *got.TriggeredByUserID != "u1" ||
		got.StoppedByUserID == nil || *got.StoppedByUserID != "u1" {
		t.Fatalf("row = %+v, %v", got, err)
	}
}

// A connection records one active run per service instance: a fresh
// execution ID for a busy instance inserts nothing, so a daemon can't mint
// rows. Another connection, or the same instance once its run ended, can.
func TestInsertServiceExecution_OneActiveRunPerInstance(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	dbtest.EnsureTask(t, r.db, "svc", "r1")
	run := func(id, conn string) domain.Execution {
		instance := 0
		return domain.Execution{ID: id, TaskID: "svc", RunnerID: "r1", RunnerConnectionID: &conn,
			ServiceInstance: &instance, CreatedAt: time.UnixMilli(1000)}
	}
	for _, c := range []struct {
		exec domain.Execution
		want bool
	}{
		{run("e1", "c1"), true},
		{run("e1", "c1"), false}, // the same run's later update
		{run("e2", "c1"), false}, // a second run of a busy instance
		{run("e3", "c2"), true},  // another connection
	} {
		got, err := r.InsertServiceExecution(ctx, c.exec)
		if err != nil || got != c.want {
			t.Fatalf("insert %s on %s = %v, %v; want %v", c.exec.ID, *c.exec.RunnerConnectionID, got, err, c.want)
		}
	}
	if _, err := r.db.ExecContext(ctx, "UPDATE executions SET status = 'ok' WHERE id = 'e1'"); err != nil {
		t.Fatal(err)
	}
	if got, err := r.InsertServiceExecution(ctx, run("e4", "c1")); err != nil || !got {
		t.Fatalf("next run after the last ended = %v, %v; want inserted", got, err)
	}
}
