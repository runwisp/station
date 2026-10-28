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
		Registry:    liveRegistry(), // empty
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
		Registry:    liveRegistry(domain.RunnerConnection{ID: "c1"}, domain.RunnerConnection{ID: "c2", RunnerID: "r2"}),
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
		Registry:    liveRegistry(), // runner offline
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

