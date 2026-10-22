package worker

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/cron"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/services/scheduler/dispatch"
	"github.com/runwisp/station-backend/internal/services/scheduler/timeouts"
)

func TestProcessOrg_ExpiredRunningReaped(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	execs := &memExecs{
		expired: []domain.Execution{
			{ID: "x1", TaskID: "task1", RunnerID: "r1", Status: domain.ExecutionStatusRunning},
		},
	}
	bundle := OrgRepos{
		Schedules:  &memSchedules{},
		Tasks:      &memTasks{tasks: map[string]domain.Task{"task1": {ID: "task1", RunnerID: "r1"}}},
		Runners:    &memRunners{runners: map[string]domain.Runner{"r1": {ID: "r1"}}},
		Executions: execs,
		Triggers:   &memTriggers{},
	}
	disp := dispatch.New(dispatch.Deps{
		Registry:    liveRegistry(),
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
	if len(execs.terminal) != 1 || execs.terminal[0] != "x1" {
		t.Errorf("expected x1 terminated, got %v", execs.terminal)
	}
}

// newSweepWorker builds the worker + bundle for the ack-deadline sweep tests.
func newSweepWorker(clk timex.Clock, execs *memExecs, conns []domain.RunnerConnection) *Worker {
	bundle := OrgRepos{
		Schedules:  &memSchedules{},
		Tasks:      &memTasks{tasks: map[string]domain.Task{"task1": {ID: "task1", RunnerID: "r1", Enabled: true}}},
		Runners:    &memRunners{runners: map[string]domain.Runner{"r1": {ID: "r1", Enabled: true}}},
		Executions: execs,
		Triggers:   &memTriggers{},
		Inserter:   &memInserter{execs: execs},
	}
	disp := dispatch.New(dispatch.Deps{
		Registry:    liveRegistry(conns...),
		Concurrency: memstate.NewConcurrencyChecker(nil),
		Publisher:   fakePublisher{},
		Clock:       clk,
		Logger:      slog.Default(),
	})
	return New(Deps{
		Wake:        memstate.NewWakeIndex(),
		Concurrency: memstate.NewConcurrencyChecker(nil),
		Publisher:   fakePublisher{},
		Repos:       &memFactory{bundle: bundle},
		Dispatcher:  disp,
		Cron:        cron.NewEvaluator(),
		Clock:       clk,
		Logger:      slog.Default(),
	})
}

func TestProcessOrg_AckExpiredRedispatches(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	execs := &memExecs{
		ackExpired: []domain.Execution{{
			ID: "x1", TaskID: "task1", RunnerID: "r1",
			Status: domain.ExecutionStatusDispatched, AckAttempts: 0,
		}},
	}
	w := newSweepWorker(clk, execs, []domain.RunnerConnection{{ID: "c-new"}})
	if _, err := w.processOrg(context.Background(), "org1"); err != nil {
		t.Fatalf("ProcessOrg: %v", err)
	}
	if len(execs.redispatched) != 1 || execs.redispatched[0] != "x1" {
		t.Errorf("expected redispatch of x1, got %v", execs.redispatched)
	}
	if len(execs.terminal) != 0 {
		t.Errorf("must not terminalize while redispatch budget remains: %v", execs.terminal)
	}
}

func TestProcessOrg_AckExpiredBudgetSpentTerminalizes(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	execs := &memExecs{
		ackExpired: []domain.Execution{{
			ID: "x1", TaskID: "task1", RunnerID: "r1",
			Status: domain.ExecutionStatusDispatched, AckAttempts: timeouts.MaxAckRedispatch,
		}},
	}
	w := newSweepWorker(clk, execs, []domain.RunnerConnection{{ID: "c1"}})
	if _, err := w.processOrg(context.Background(), "org1"); err != nil {
		t.Fatalf("ProcessOrg: %v", err)
	}
	if len(execs.redispatched) != 0 {
		t.Errorf("budget spent, no more redispatches: %v", execs.redispatched)
	}
	if len(execs.terminal) != 1 || execs.terminalKinds["x1"] != domain.ExecutionStatusErr {
		t.Errorf("expected err terminal for x1, got %v %v", execs.terminal, execs.terminalKinds)
	}
}

