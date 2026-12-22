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
	"github.com/runwisp/station-backend/internal/testutil"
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
		Registry:    testutil.LiveRegistry(),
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
		Registry:    testutil.LiveRegistry(conns...),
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

func TestProcessOrg_AckExpiredOfflineTerminalizes(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	execs := &memExecs{
		ackExpired: []domain.Execution{{
			ID: "x1", TaskID: "task1", RunnerID: "r1",
			Status: domain.ExecutionStatusDispatched, AckAttempts: 0,
		}},
	}
	w := newSweepWorker(clk, execs, nil) // runner offline
	if _, err := w.processOrg(context.Background(), "org1"); err != nil {
		t.Fatalf("ProcessOrg: %v", err)
	}
	if len(execs.terminal) != 1 || execs.terminalKinds["x1"] != domain.ExecutionStatusErr {
		t.Errorf("expected err terminal for offline unacked x1, got %v %v", execs.terminal, execs.terminalKinds)
	}
}

// A dispatch whose daemon dropped before acking may have started: with a
// disconnect grace the row waits for the daemon (re-armed on its connection)
// instead of ending err/dispatch-timeout, which a returning daemon could not
// correct. Once the budget is spent it still ends.
func TestProcessOrg_AckExpiredOfflineAwaitsReconnect(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	conn := "c-dead"
	execs := &memExecs{
		ackExpired: []domain.Execution{{
			ID: "x1", TaskID: "task1", RunnerID: "r1", RunnerConnectionID: &conn,
			Status: domain.ExecutionStatusDispatched, AckAttempts: 0,
		}},
	}
	w := newSweepWorker(timex.NewFakeAt(now), execs, nil) // runner offline
	w.disconnectGrace = 30 * time.Second
	w.firstCycles.Begin("org1", now.Add(-time.Hour), w.disconnectGrace)
	if _, err := w.processOrg(context.Background(), "org1"); err != nil {
		t.Fatalf("ProcessOrg: %v", err)
	}
	if len(execs.terminal) != 0 || len(execs.redispatched) != 1 {
		t.Fatalf("want re-armed, not ended: terminal=%v redispatched=%v", execs.terminal, execs.redispatched)
	}

	execs.ackExpired[0].AckAttempts = timeouts.MaxAckRedispatch
	if _, err := w.processOrg(context.Background(), "org1"); err != nil {
		t.Fatalf("ProcessOrg: %v", err)
	}
	if execs.terminalKinds["x1"] != domain.ExecutionStatusErr {
		t.Fatalf("budget spent: want err terminal, got %v", execs.terminalKinds)
	}
}

// An org's first cycle in this process starts its disconnect grace: before it
// ends, a lapsed ack deadline may only mean the daemon has not reconnected yet,
// so the row is left alone and the org parks once, at the end of the grace
// (also with nothing else due). The first cycle past it reconciles the
// connections this process never saw, once, and then the row.
func TestProcessOrg_FirstCycleGrace(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	lapsed := now.Add(-time.Minute)
	execs := &memExecs{
		ackExpired: []domain.Execution{{
			ID: "x1", TaskID: "task1", RunnerID: "r1",
			Status: domain.ExecutionStatusDispatched, AckAttempts: timeouts.MaxAckRedispatch,
		}},
		ackDeadline: &lapsed,
	}
	w := newSweepWorker(clk, execs, nil) // runner offline: would terminalize
	w.disconnectGrace = 30 * time.Second
	var sweeps []time.Time
	w.sweepUnseen = func(_ context.Context, _ string, firstCycle time.Time) error {
		sweeps = append(sweeps, firstCycle)
		return nil
	}
	wake, err := w.processOrg(context.Background(), "org1")
	if err != nil {
		t.Fatalf("ProcessOrg: %v", err)
	}
	if len(execs.terminal) != 0 || len(execs.redispatched) != 0 || len(sweeps) != 0 {
		t.Errorf("acted inside the grace: terminal=%v redispatched=%v sweeps=%v", execs.terminal, execs.redispatched, sweeps)
	}
	if end := now.Add(w.disconnectGrace); !wake.Equal(end) {
		t.Errorf("wake = %v, want the end of the grace %v", wake, end)
	}
	idle, _ := EarliestWake(context.Background(), OrgRepos{Executions: &memExecs{}}, now, now.Add(w.disconnectGrace), nil)
	if !idle.Equal(now.Add(w.disconnectGrace)) {
		t.Errorf("idle org wake = %v, want the end of the grace", idle)
	}

	clk.Advance(w.disconnectGrace)
	for range 2 {
		if _, err := w.processOrg(context.Background(), "org1"); err != nil {
			t.Fatalf("ProcessOrg: %v", err)
		}
	}
	if len(sweeps) != 1 || !sweeps[0].Equal(now) {
		t.Errorf("sweeps = %v, want one, with the first cycle %v", sweeps, now)
	}
	if len(execs.terminal) == 0 || execs.terminalKinds["x1"] != domain.ExecutionStatusErr {
		t.Errorf("x1 not reconciled after the grace: %v %v", execs.terminal, execs.terminalKinds)
	}
}

func TestProcessOrg_StopDeadlineExpiredAbandons(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	execs := &memExecs{
		ackExpired: []domain.Execution{{
			ID: "x1", TaskID: "task1", RunnerID: "r1",
			Status: domain.ExecutionStatusStopping,
		}},
	}
	w := newSweepWorker(clk, execs, []domain.RunnerConnection{{ID: "c1"}})
	if _, err := w.processOrg(context.Background(), "org1"); err != nil {
		t.Fatalf("ProcessOrg: %v", err)
	}
	if len(execs.terminal) != 1 || execs.terminalKinds["x1"] != domain.ExecutionStatusStopped {
		t.Errorf("expected stopped terminal for x1, got %v %v", execs.terminal, execs.terminalKinds)
	}
	if len(execs.redispatched) != 0 {
		t.Errorf("stopping rows must never redispatch: %v", execs.redispatched)
	}
}
