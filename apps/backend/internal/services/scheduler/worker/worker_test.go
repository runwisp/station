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

func TestProcessOrg_CronInsertsAndDispatches(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	scheds := &memSchedules{
		due: []domain.Schedule{
			{
				ID:        "s1",
				TaskID:    "task1",
				Cron:      "*/5 * * * *",
				Timezone:  "UTC",
				Enabled:   true,
				NextRunAt: &now,
			},
		},
	}
	tasks := &memTasks{tasks: map[string]domain.Task{
		"task1": {ID: "task1", RunnerID: "r1", Enabled: true},
	}}
	runners := &memRunners{runners: map[string]domain.Runner{
		"r1": {ID: "r1", Enabled: true},
	}}
	execs := &memExecs{rows: map[string]domain.Execution{}}
	bundle := OrgRepos{
		Schedules:  scheds,
		Tasks:      tasks,
		Runners:    runners,
		Executions: execs,
		Triggers:   &memTriggers{},
		Inserter:   &memInserter{execs: execs},
	}
	disp := dispatch.New(dispatch.Deps{
		Registry:    testutil.LiveRegistry(domain.RunnerConnection{ID: "c1"}),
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

	// Pre-stage: process should insert a pending row from schedule, then it
	// won't be in pendingDue (we don't auto-feed). Run a second pass with the
	// inserted row staged into pendingDue.
	if _, err := w.processOrg(context.Background(), "org1"); err != nil {
		t.Fatalf("ProcessOrg #1: %v", err)
	}
	if len(execs.insertedNew) != 1 {
		t.Fatalf("expected 1 inserted pending, got %d", len(execs.insertedNew))
	}
	// next_run_at advanced.
	if got := scheds.saved["s1"]; got.IsZero() || !got.After(now) {
		t.Errorf("next_run_at not advanced: %v", got)
	}

	// Stage the freshly-inserted pending into the due list and run again.
	execs.pendingDue = []domain.Execution{execs.insertedNew[0]}
	if _, err := w.processOrg(context.Background(), "org1"); err != nil {
		t.Fatalf("ProcessOrg #2: %v", err)
	}
	if len(execs.dispatched) != 1 {
		t.Errorf("expected 1 dispatched, got %d", len(execs.dispatched))
	}
}

func TestProcessOrg_OutOfSyncTaskDoesNotFire(t *testing.T) {
	// A task removed/renamed in the runner's TOML keeps its lingering schedule
	// rows, but its due ticks must NOT enqueue: dispatching a config reference
	// the runner can no longer resolve would only produce doomed executions.
	// A disabled runner is paused the same way.
	for _, c := range []struct {
		name   string
		task   domain.Task
		runner domain.Runner
	}{
		{"out of sync", domain.Task{ID: "task1", RunnerID: "r1", Enabled: true, DeletedAt: &time.Time{}}, domain.Runner{ID: "r1", Enabled: true}},
		{"runner disabled", domain.Task{ID: "task1", RunnerID: "r1", Enabled: true}, domain.Runner{ID: "r1"}},
	} {
		t.Run(c.name, func(t *testing.T) { testPausedTaskDoesNotFire(t, c.task, c.runner) })
	}
}

func testPausedTaskDoesNotFire(t *testing.T, task domain.Task, runner domain.Runner) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	scheds := &memSchedules{
		due: []domain.Schedule{
			{ID: "s1", TaskID: "task1", Cron: "*/5 * * * *", Timezone: "UTC", Enabled: true, NextRunAt: &now},
		},
	}
	tasks := &memTasks{tasks: map[string]domain.Task{"task1": task}}
	runners := &memRunners{runners: map[string]domain.Runner{"r1": runner}}
	execs := &memExecs{rows: map[string]domain.Execution{}}
	bundle := OrgRepos{
		Schedules:  scheds,
		Tasks:      tasks,
		Runners:    runners,
		Executions: execs,
		Triggers:   &memTriggers{},
		Inserter:   &memInserter{execs: execs},
	}
	disp := dispatch.New(dispatch.Deps{
		Registry:    testutil.LiveRegistry(domain.RunnerConnection{ID: "c1"}),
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
		t.Errorf("paused task fired %d executions, want 0", len(execs.insertedNew))
	}
	// The tick is still consumed (next_run_at advances) so it does not re-list
	// every pass.
	if got := scheds.saved["s1"]; got.IsZero() || !got.After(now) {
		t.Errorf("next_run_at not advanced past the skipped tick: %v", got)
	}
}

func TestProcessOrg_SeedsNewScheduleWithoutFiring(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 30, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	scheds := &memSchedules{
		needInit: []domain.Schedule{
			{ID: "s1", TaskID: "task1", Cron: "* * * * *", Timezone: "UTC", Enabled: true},
		},
	}
	tasks := &memTasks{tasks: map[string]domain.Task{"task1": {ID: "task1", RunnerID: "r1", Enabled: true}}}
	runners := &memRunners{runners: map[string]domain.Runner{"r1": {ID: "r1", Enabled: true}}}
	execs := &memExecs{rows: map[string]domain.Execution{}}
	bundle := OrgRepos{
		Schedules:  scheds,
		Tasks:      tasks,
		Runners:    runners,
		Executions: execs,
		Triggers:   &memTriggers{},
		Inserter:   &memInserter{execs: execs},
	}
	disp := dispatch.New(dispatch.Deps{
		Registry:    testutil.LiveRegistry(domain.RunnerConnection{ID: "c1"}),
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
	// Seeding must NOT enqueue an execution at creation time.
	if len(execs.insertedNew) != 0 {
		t.Errorf("seeding a new schedule should not fire it: got %d executions", len(execs.insertedNew))
	}
	// next_run_at must be set to the next minute boundary (12:01:00), strictly
	// in the future relative to the 12:00:30 creation instant.
	got, ok := scheds.saved["s1"]
	if !ok {
		t.Fatalf("next_run_at was never seeded")
	}
	want := time.Date(2026, 1, 1, 12, 1, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Errorf("seeded next_run_at = %v, want %v", got, want)
	}
}

// A full seed batch re-wakes the org at once: unseeded schedules are no wake
// candidate, so the rest would otherwise wait for the soonest seeded tick
// (here a day away) and miss their first fires.
func TestProcessOrg_FullSeedBatchRewakesSoon(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 30, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	scheds := &memSchedules{}
	for i := range MaxDueSchedulesPerCycle {
		scheds.needInit = append(scheds.needInit, domain.Schedule{ID: fmt.Sprint("s", i), TaskID: "task1", Cron: "0 0 * * *", Timezone: "UTC", Enabled: true})
	}
	execs := &memExecs{rows: map[string]domain.Execution{}}
	bundle := OrgRepos{
		Schedules:  scheds,
		Tasks:      &memTasks{tasks: map[string]domain.Task{"task1": {ID: "task1", RunnerID: "r1", Enabled: true}}},
		Runners:    &memRunners{runners: map[string]domain.Runner{"r1": {ID: "r1", Enabled: true}}},
		Executions: execs,
		Triggers:   &memTriggers{},
		Inserter:   &memInserter{execs: execs},
	}
	w := New(Deps{
		Wake:        memstate.NewWakeIndex(),
		Concurrency: memstate.NewConcurrencyChecker(nil),
		Publisher:   fakePublisher{},
		Repos:       &memFactory{bundle: bundle},
		Dispatcher:  dispatch.New(dispatch.Deps{Registry: testutil.LiveRegistry(), Concurrency: memstate.NewConcurrencyChecker(nil), Publisher: fakePublisher{}, Clock: clk, Logger: slog.Default()}),
		Cron:        cron.NewEvaluator(),
		Clock:       clk,
		Logger:      slog.Default(),
	})
	wake, err := w.processOrg(context.Background(), "org1")
	if err != nil {
		t.Fatalf("ProcessOrg: %v", err)
	}
	if limit := now.Add(MinRewake); wake.After(limit) {
		t.Errorf("wake = %v, want by %v with schedules left to seed", wake, limit)
	}
}
