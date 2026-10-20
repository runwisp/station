package dispatch

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/services/scheduler/offlinebackoff"
	"github.com/runwisp/station-backend/internal/services/scheduler/timeouts"
)

func TestDecide_Reap(t *testing.T) {
	clk := timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	reg := liveRegistry()
	conc := memstate.NewConcurrencyChecker(nil)
	pub := &fakePublisher{}
	repo := &fakeRepo{}
	d := newDispatcher(reg, conc, pub, clk)

	exec := domain.Execution{ID: "x1", DispatchAttempts: offlinebackoff.MaxAttempts}
	got, err := d.Decide(context.Background(), repo, fakeInserter{repo: repo}, "org1", exec, domain.Task{ID: "t1", Enabled: true}, domain.Runner{ID: "r1"}, PostEffectsRepos{Tasks: repo, Triggers: repo})
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if got != DecisionReap {
		t.Errorf("got %v want %v", got, DecisionReap)
	}
	if len(repo.terminal) != 1 || repo.terminal[0] != "x1" {
		t.Errorf("terminal: %v", repo.terminal)
	}
}

func TestDecide_OfflineRunner(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	reg := liveRegistry() // empty registry
	conc := memstate.NewConcurrencyChecker(nil)
	pub := &fakePublisher{}
	repo := &fakeRepo{}
	d := newDispatcher(reg, conc, pub, clk)

	exec := domain.Execution{ID: "x1", DispatchAttempts: 0}
	got, err := d.Decide(context.Background(), repo, fakeInserter{repo: repo}, "org1", exec, domain.Task{ID: "t1", Enabled: true}, domain.Runner{ID: "r1"}, PostEffectsRepos{})
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if got != DecisionDeferOffline {
		t.Errorf("got %v want %v", got, DecisionDeferOffline)
	}
	if repo.incremented != 1 {
		t.Errorf("incremented=%d want 1", repo.incremented)
	}
	wantNext := now.Add(1 * time.Minute)
	if !repo.lastDispatchAfter.Equal(wantNext) {
		t.Errorf("dispatchAfter=%v want %v", repo.lastDispatchAfter, wantNext)
	}
	// Per-attempt offline deferrals are no longer journalled: the live banner
	// reads dispatch_attempts + dispatch_after off the row. Writing one event
	// per pending per wake was the execution_events spam this fix removed.
	if len(repo.events) != 0 {
		t.Errorf("offline defer must write no timeline event, got %v", repo.events)
	}
}

func TestDecide_Happy_MarkDispatched(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	reg := liveRegistry(
		domain.RunnerConnection{ID: "c1"},
	)
	conc := memstate.NewConcurrencyChecker(nil)
	pub := &fakePublisher{}
	dp := &fakeDispatchPublisher{}
	repo := &fakeRepo{}
	d := newDispatcherWithQueue(reg, conc, pub, dp, clk)

	timeout := 5_000
	exec := domain.Execution{
		ID:          "x1",
		Priority:    7,
		TriggeredBy: domain.TriggerCodeSchedule,
		InputValues: map[string]string{"k": "v"},
	}
	task := domain.Task{ID: "t1", Enabled: true, Name: "build", Timeout: &timeout}
	got, err := d.Decide(context.Background(), repo, fakeInserter{repo: repo}, "org1", exec, task, domain.Runner{ID: "r1"}, PostEffectsRepos{})
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if got != DecisionDispatch {
		t.Errorf("got %v want %v", got, DecisionDispatch)
	}
	if len(repo.dispatched) != 1 || repo.dispatched[0] != "x1" {
		t.Errorf("dispatched: %v", repo.dispatched)
	}
	if repo.dispatchedDeadline == nil {
		t.Fatal("expected expected_terminal_by to be set")
	}
	// 5s timeout + 5s default gracefulStop + 30s grace.
	wantDeadline := now.Add(40 * time.Second)
	if !repo.dispatchedDeadline.Equal(wantDeadline) {
		t.Errorf("deadline=%v want %v", *repo.dispatchedDeadline, wantDeadline)
	}
	if len(dp.calls) != 1 {
		t.Fatalf("expected 1 dispatch publish, got %d", len(dp.calls))
	}
	got1 := dp.calls[0]
	if got1.cmd.OrgID != "org1" || got1.cmd.RunnerID != "r1" || got1.cmd.ConnectionID != "c1" {
		t.Errorf("cmd identity: %+v", got1.cmd)
	}
	if got1.cmd.TaskName != "build" || got1.cmd.Priority != 7 {
		t.Errorf("cmd metadata: %+v", got1.cmd)
	}
	if got1.cmd.TriggeredBy != string(domain.TriggerSchedule) {
		t.Errorf("triggeredBy=%q want %q", got1.cmd.TriggeredBy, domain.TriggerSchedule)
	}
	if got1.cmd.Timeout != 5000 {
		t.Errorf("timeout=%d", got1.cmd.Timeout)
	}
	if v, ok := got1.cmd.InputValues["k"]; !ok || v != "v" {
		t.Errorf("inputValues lost: %+v", got1.cmd.InputValues)
	}
}

