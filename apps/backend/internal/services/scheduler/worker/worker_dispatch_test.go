package worker

import (
	"context"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/cron"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/services/scheduler/dispatch"
	"github.com/runwisp/station-backend/internal/testutil"
)

func TestProcessOrg_OfflineRunnerEscalates(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	execs := &memExecs{
		pendingDue: []domain.Execution{{
			ID:               "x1",
			TaskID:           "task1",
			RunnerID:         "r1",
			Status:           domain.ExecutionStatusPending,
			DispatchAttempts: 0,
		}},
	}
	bundle := OrgRepos{
		Schedules:  &memSchedules{},
		Tasks:      &memTasks{tasks: map[string]domain.Task{"task1": {ID: "task1", RunnerID: "r1", Enabled: true}}},
		Runners:    &memRunners{runners: map[string]domain.Runner{"r1": {ID: "r1", Enabled: true}}},
		Executions: execs,
		Triggers:   &memTriggers{},
	}
	disp := dispatch.New(dispatch.Deps{
		Registry:    testutil.LiveRegistry(), // empty
		Concurrency: memstate.NewConcurrencyChecker(nil),
		Publisher:   fakePublisher{},
		Clock:       clk,
		Logger:      slog.Default(),
	})
	w := New(Deps{
		Wake:        memstate.NewWakeIndex(),
		Concurrency: memstate.NewConcurrencyChecker(nil),
		Publisher:   fakePublisher{},
		Repos:       &memFactory{bundle: bundle},
		Dispatcher:  disp,
		Cron:        cron.NewEvaluator(),
		Clock:       clk,
		Logger:      slog.Default(),
	})
	if _, err := w.processOrg(context.Background(), "org1"); err != nil {
		t.Fatalf("ProcessOrg: %v", err)
	}
	// The offline backlog is deferred in one bulk UPDATE per runner, never via
	// a per-row IncrementDispatchAttempts.
	if len(execs.deferCalls) != 1 || execs.deferCalls[0] != "r1" {
		t.Errorf("expected one bulk defer for r1, got %v", execs.deferCalls)
	}
	if len(execs.incremented) != 0 {
		t.Errorf("offline backlog must not increment per-row: %v", execs.incremented)
	}
	if len(execs.dispatched) != 0 {
		t.Errorf("offline runner should not dispatch: %v", execs.dispatched)
	}
}

// TestDispatchPendings_TerminateTaskDoesNotStarveOthers pins that a saturated
// concurrencyBehavior=terminate task must NOT halt org-wide dispatch. taskA is
// at its limit (its pendings park while its older run stops) and sits ahead of
// taskB in the priority-ordered pending list; taskB still has a slot and must
// dispatch in the SAME cycle.
func TestDispatchPendings_TerminateTaskDoesNotStarveOthers(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	one := 1
	execs := &memExecs{
		pendingDue: []domain.Execution{
			// taskA pendings come first (higher priority); both must be skipped.
			{ID: "a1", TaskID: "taskA", RunnerID: "r1", Status: domain.ExecutionStatusPending},
			{ID: "a2", TaskID: "taskA", RunnerID: "r1", Status: domain.ExecutionStatusPending},
			{ID: "b1", TaskID: "taskB", RunnerID: "r2", Status: domain.ExecutionStatusPending},
		},
	}
	bundle := OrgRepos{
		Schedules: &memSchedules{},
		Tasks: &memTasks{tasks: map[string]domain.Task{
			"taskA": {ID: "taskA", RunnerID: "r1", Enabled: true, ConcurrencyLimit: &one, ConcurrencyBehavior: domain.ConcurrencyBehaviorTerminate},
			"taskB": {ID: "taskB", RunnerID: "r2", Enabled: true, ConcurrencyBehavior: domain.ConcurrencyBehaviorQueue},
		}},
		Runners: &memRunners{runners: map[string]domain.Runner{
			"r1": {ID: "r1", Enabled: true},
			"r2": {ID: "r2", Enabled: true},
		}},
		Executions: execs,
		Triggers:   &memTriggers{},
		Inserter:   &memInserter{execs: execs},
	}
	// taskA is at its limit: its one slot is taken.
	conc := memstate.NewConcurrencyChecker(nil)
	_, _ = conc.TryClaim(context.Background(), "org1", "r1", "taskA", 0, 1)
	disp := dispatch.New(dispatch.Deps{
		Registry:    testutil.LiveRegistry(domain.RunnerConnection{ID: "c1"}, domain.RunnerConnection{ID: "c2", RunnerID: "r2"}),
		Concurrency: conc,
		Publisher:   fakePublisher{},
		Clock:       clk,
		Logger:      slog.Default(),
	})
	w := New(Deps{
		Wake:        memstate.NewWakeIndex(),
		Concurrency: memstate.NewConcurrencyChecker(nil),
		Publisher:   fakePublisher{},
		Repos:       &memFactory{bundle: bundle},
		Dispatcher:  disp,
		Cron:        cron.NewEvaluator(),
		Clock:       clk,
		Logger:      slog.Default(),
	})
	if err := w.dispatchPendings(context.Background(), "org1", bundle, now); err != nil {
		t.Fatalf("dispatchPendings: %v", err)
	}
	if len(execs.dispatched) != 1 || execs.dispatched[0] != "b1" {
		t.Errorf("taskB must dispatch despite saturated terminate taskA ahead of it; dispatched = %v", execs.dispatched)
	}
}

// TestDispatchPendings_OfflineBacklogBulkDefersWithoutPerRowWork pins the
// offline-spam fix: a backlog of N (> MaxPendingsPerCycle) pendings on one
// offline runner must (a) defer the ENTIRE backlog, incl. rows beyond the
// listed 256-window, in a single bulk UPDATE per runner, (b) do NO per-row
// work: zero IncrementDispatchAttempts, zero task/runner joins (the bulk
// UPDATE keys off runner_id alone), and zero dispatches, and (c) classify the
// runner's liveness with a single registry lookup, not one per pending. The
// old per-row path produced one IncrementDispatchAttempts + one timeline
// event + one INFO log line per pending per wake, capped (and re-woken) at 256.
func TestDispatchPendings_OfflineBacklogBulkDefersWithoutPerRowWork(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	const backlog = MaxPendingsPerCycle + 44 // exceeds the listed window
	pendings := make([]domain.Execution, backlog)
	for i := range pendings {
		pendings[i] = domain.Execution{
			ID:       fmt.Sprintf("x%d", i),
			TaskID:   "task1",
			RunnerID: "r1",
			Status:   domain.ExecutionStatusPending,
		}
	}
	execs := &memExecs{pendingDue: pendings}
	tasks := &memTasks{tasks: map[string]domain.Task{"task1": {ID: "task1", RunnerID: "r1", Enabled: true}}}
	runners := &memRunners{runners: map[string]domain.Runner{"r1": {ID: "r1", Enabled: true}}}
	bundle := OrgRepos{
		Schedules:  &memSchedules{},
		Tasks:      tasks,
		Runners:    runners,
		Executions: execs,
		Triggers:   &memTriggers{},
		Inserter:   &memInserter{execs: execs},
	}
	disp := dispatch.New(dispatch.Deps{
		Registry:    testutil.LiveRegistry(), // runner offline
		Concurrency: memstate.NewConcurrencyChecker(nil),
		Publisher:   fakePublisher{},
		Clock:       clk,
		Logger:      slog.Default(),
	})
	w := New(Deps{
		Wake:        memstate.NewWakeIndex(),
		Concurrency: memstate.NewConcurrencyChecker(nil),
		Publisher:   fakePublisher{},
		Repos:       &memFactory{bundle: bundle},
		Dispatcher:  disp,
		Cron:        cron.NewEvaluator(),
		Clock:       clk,
		Logger:      slog.Default(),
	})
	if err := w.dispatchPendings(context.Background(), "org1", bundle, now); err != nil {
		t.Fatalf("dispatchPendings: %v", err)
	}
	if len(execs.deferCalls) != 1 || execs.deferCalls[0] != "r1" {
		t.Errorf("expected exactly one bulk defer for r1, got %v", execs.deferCalls)
	}
	if len(execs.incremented) != 0 {
		t.Errorf("offline backlog must not increment per-row: %d", len(execs.incremented))
	}
	if len(execs.dispatched) != 0 {
		t.Errorf("offline runner must not dispatch: %v", execs.dispatched)
	}
	// One cached join per task: a disabled task's backlog is skipped even
	// while its runner is offline.
	if tasks.fetches != 1 {
		t.Errorf("offline backlog must join its task once, got %d fetches", tasks.fetches)
	}
	if runners.fetches != 0 {
		t.Errorf("offline backlog must skip the runner join entirely, got %d fetches", runners.fetches)
	}
}

func TestProcessOrg_QueueCapStopsBacklogGrowth(t *testing.T) {
	// Offline-runner regression: a due schedule whose task already has
	// maxQueueSize pending rows must NOT insert another one when
	// concurrencyBehavior=queue (the default). Without the cap a 5-min cron
	// against an offline runner grows the backlog unboundedly.
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	one := 1
	scheds := &memSchedules{
		due: []domain.Schedule{
			{ID: "s1", TaskID: "task1", Cron: "*/5 * * * *", Timezone: "UTC", Enabled: true, NextRunAt: &now},
		},
	}
	tasks := &memTasks{tasks: map[string]domain.Task{
		"task1": {ID: "task1", RunnerID: "r1", Enabled: true, MaxQueueSize: &one, ConcurrencyBehavior: domain.ConcurrencyBehaviorQueue},
	}}
	runners := &memRunners{runners: map[string]domain.Runner{"r1": {ID: "r1", Enabled: true}}}
	execs := &memExecs{pendingCount: 1} // queue already at capacity
	bundle := OrgRepos{
		Schedules:  scheds,
		Tasks:      tasks,
		Runners:    runners,
		Executions: execs,
		Triggers:   &memTriggers{},
		Inserter:   &memInserter{execs: execs},
	}
	disp := dispatch.New(dispatch.Deps{
		Registry:    testutil.LiveRegistry(), // runner offline
		Concurrency: memstate.NewConcurrencyChecker(nil),
		Publisher:   fakePublisher{},
		Clock:       clk,
		Logger:      slog.Default(),
	})
	w := New(Deps{
		Wake:        memstate.NewWakeIndex(),
		Concurrency: memstate.NewConcurrencyChecker(nil),
		Publisher:   fakePublisher{},
		Repos:       &memFactory{bundle: bundle},
		Dispatcher:  disp,
		Cron:        cron.NewEvaluator(),
		Clock:       clk,
		Logger:      slog.Default(),
	})
	if _, err := w.processOrg(context.Background(), "org1"); err != nil {
		t.Fatalf("ProcessOrg: %v", err)
	}
	if len(execs.insertedNew) != 0 {
		t.Errorf("queue at cap must drop the new execution, inserted %d", len(execs.insertedNew))
	}
	// The schedule still advances so the broken state doesn't busy-loop.
	if got := scheds.saved["s1"]; got.IsZero() || !got.After(now) {
		t.Errorf("next_run_at not advanced: %v", got)
	}
}

// TestProcessOrg_QueuedRowDispatchesAfterSiblingTerminal: a row queued behind
// a running sibling must not sit out QueueFallback once the sibling's
// terminal frees the slot: the terminal rewinds it and the next cycle
// dispatches it.
func TestProcessOrg_QueuedRowDispatchesAfterSiblingTerminal(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	queuedAt := now.Add(-time.Minute)
	execs := &memExecs{
		expired: []domain.Execution{
			{ID: "x1", TaskID: "task1", RunnerID: "r1", Status: domain.ExecutionStatusRunning},
		},
		queued: []domain.Execution{
			{ID: "x2", TaskID: "task1", RunnerID: "r1", Status: domain.ExecutionStatusPending, QueuedAt: &queuedAt},
		},
	}
	w := newSweepWorker(clk, execs, []domain.RunnerConnection{{ID: "c1"}})

	next, err := w.processOrg(context.Background(), "org1")
	if err != nil {
		t.Fatalf("ProcessOrg #1: %v", err)
	}
	if len(execs.terminal) != 1 || len(execs.dispatched) != 0 {
		t.Fatalf("cycle 1: terminal=%v dispatched=%v", execs.terminal, execs.dispatched)
	}
	if len(execs.queued) != 0 {
		t.Fatalf("sibling terminal did not rewind the queued row: %v", execs.queued)
	}

	execs.expired = nil
	clk.Set(next)
	if _, err := w.processOrg(context.Background(), "org1"); err != nil {
		t.Fatalf("ProcessOrg #2: %v", err)
	}
	if len(execs.dispatched) != 1 || execs.dispatched[0] != "x2" {
		t.Errorf("cycle 2 dispatched=%v want [x2]", execs.dispatched)
	}
}

// TestProcessOrg_HeldSlotCapsPark: an org whose concurrency slots are held by
// a run with no deadline must not park past HeldSlotRewake, or the counters'
// TTL lapses mid-run (nothing else refreshes them) and the limit over-admits.
func TestProcessOrg_HeldSlotCapsPark(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	execs := &memExecs{}
	w := newSweepWorker(timex.NewFakeAt(now), execs, nil)

	next, err := w.processOrg(context.Background(), "org1")
	if err != nil || !next.Equal(now.Add(FarFutureWake)) {
		t.Fatalf("idle: got %v, %v; want %v", next, err, now.Add(FarFutureWake))
	}

	execs.activeRunners = map[string]int{"r1": 1}
	next, err = w.processOrg(context.Background(), "org1")
	if err != nil || !next.Equal(now.Add(HeldSlotRewake)) {
		t.Fatalf("held: got %v, %v; want %v", next, err, now.Add(HeldSlotRewake))
	}
}
