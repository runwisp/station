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

// TestFireDueSchedules_ExactlyOnceAcrossConcurrentCycles is the
// duplicate-cron-fire regression: two cycles list the same due tick (lease
// expiry mid-cycle, a Bump-resurface, or a restart overlapping the old
// process) and both try to fire it. The deterministic idempotency key
// plus the unique index must admit exactly one pending execution, and the CAS
// next_run_at advance must move exactly once.
func TestFireDueSchedules_ExactlyOnceAcrossConcurrentCycles(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	due := now // the tick instant
	scheds := &memSchedules{
		due: []domain.Schedule{
			{ID: "s1", TaskID: "task1", Cron: "*/5 * * * *", Timezone: "UTC", Enabled: true, NextRunAt: &due},
		},
	}
	tasks := &memTasks{tasks: map[string]domain.Task{
		"task1": {ID: "task1", RunnerID: "r1", Enabled: true},
	}}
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
	newWorker := func() *Worker {
		return New(Deps{
			Wake:        memstate.NewWakeIndex(),
			Concurrency: memstate.NewConcurrencyChecker(nil),
			Publisher:   fakePublisher{},
			Repos:       &memFactory{bundle: bundle},
			Dispatcher: dispatch.New(dispatch.Deps{
				Registry:    testutil.LiveRegistry(domain.RunnerConnection{ID: "c1"}),
				Concurrency: memstate.NewConcurrencyChecker(nil),
				Publisher:   fakePublisher{},
				Clock:       clk,
				Logger:      slog.Default(),
			}),
			Cron:   cron.NewEvaluator(),
			Clock:  clk,
			Logger: slog.Default(),
		})
	}
	cycleA, cycleB := newWorker(), newWorker()

	// Both cycles see the same due list (the fake never advances it), exactly
	// like two cycles racing the same tick before either CAS lands.
	if err := cycleA.fireDueSchedules(context.Background(), "org1", bundle, now); err != nil {
		t.Fatalf("cycle A fire: %v", err)
	}
	if err := cycleB.fireDueSchedules(context.Background(), "org1", bundle, now); err != nil {
		t.Fatalf("cycle B fire: %v", err)
	}

	if len(execs.insertedNew) != 1 {
		t.Fatalf("racing cycles inserted %d executions for one tick, want exactly 1", len(execs.insertedNew))
	}
	if k := execs.insertedNew[0].IdempotencyKey; k == nil || *k != "sched:s1:"+fmt.Sprint(due.UnixMilli()) {
		t.Errorf("idempotency key = %v, want deterministic sched:s1:<dueMs>", k)
	}
	if got := scheds.saved["s1"]; !got.Equal(time.Date(2026, 1, 1, 12, 5, 0, 0, time.UTC)) {
		t.Errorf("next_run_at = %v, want advanced exactly once to 12:05", got)
	}
}

// TestFireDueSchedules_ExactlyOnceWhenCyclesDisagreeOnCatchUpCount pins the
// idempotency-key fix: two cycles can compute different catch-up counts for the
// same due tick (a lease handoff shifts one cycle's `now`, so it sees a backlog
// while the other still sees a single due tick). The tick at `due` must map to
// the same key in both cycles so it fires exactly once: a key that varied with
// the counted-tick shape let that tick double-fire.
func TestFireDueSchedules_ExactlyOnceWhenCyclesDisagreeOnCatchUpCount(t *testing.T) {
	base := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	due := base // the first due tick, shared by both cycles

	scheds := &memSchedules{
		due: []domain.Schedule{
			{ID: "s1", TaskID: "task1", Cron: "*/5 * * * *", Timezone: "UTC", Enabled: true, NextRunAt: &due},
		},
	}
	tasks := &memTasks{tasks: map[string]domain.Task{
		"task1": {ID: "task1", RunnerID: "r1", Enabled: true, CatchUp: domain.MissedRunAll},
	}}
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
	newWorker := func() *Worker {
		clk := timex.NewFakeAt(base)
		return New(Deps{
			Wake:        memstate.NewWakeIndex(),
			Concurrency: memstate.NewConcurrencyChecker(nil),
			Publisher:   fakePublisher{},
			Repos:       &memFactory{bundle: bundle},
			Dispatcher: dispatch.New(dispatch.Deps{
				Registry:    testutil.LiveRegistry(domain.RunnerConnection{ID: "c1"}),
				Concurrency: memstate.NewConcurrencyChecker(nil),
				Publisher:   fakePublisher{},
				Clock:       clk,
				Logger:      slog.Default(),
			}),
			Cron:   cron.NewEvaluator(),
			Clock:  clk,
			Logger: slog.Default(),
		})
	}

	// Cycle A fires exactly at the tick: sees a single due tick (n=1).
	if err := newWorker().fireDueSchedules(context.Background(), "org1", bundle, due); err != nil {
		t.Fatalf("cycle A fire: %v", err)
	}
	// Cycle B fires 12 minutes later (its lease turn came late): now sees the
	// 12:00, 12:05, 12:10 ticks as a backlog (n=3). The 12:00 tick must dedup
	// against cycle A's insert; only the two genuinely new ticks are added.
	if err := newWorker().fireDueSchedules(context.Background(), "org1", bundle, due.Add(12*time.Minute)); err != nil {
		t.Fatalf("cycle B fire: %v", err)
	}

	if len(execs.insertedNew) != 3 {
		t.Fatalf("inserted %d executions, want 3 (12:00 once + 12:05 + 12:10)", len(execs.insertedNew))
	}
	seen := map[string]bool{}
	for _, e := range execs.insertedNew {
		if e.IdempotencyKey == nil {
			t.Fatalf("execution %s has no idempotency key", e.ID)
		}
		if seen[*e.IdempotencyKey] {
			t.Errorf("duplicate idempotency key %q, tick double-fired", *e.IdempotencyKey)
		}
		seen[*e.IdempotencyKey] = true
	}
	wantDueKey := "sched:s1:" + fmt.Sprint(due.UnixMilli())
	if !seen[wantDueKey] {
		t.Errorf("missing key for the shared 12:00 tick %q; keys=%v", wantDueKey, seen)
	}
}

// TestFireDueSchedules_JitterWithinWindow verifies the per-task start jitter:
// the advanced next_run_at must land in [exact boundary, boundary+jitter]
// (never before the boundary, never past the window) so coincident fires
// spread out without ever firing early. Run many times because the offset is
// random; the bounds must hold every time.
func TestFireDueSchedules_JitterWithinWindow(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	boundary := time.Date(2026, 1, 1, 12, 5, 0, 0, time.UTC)
	const jitterMS = 10 * 60 * 1000 // 10 minutes
	clk := timex.NewFakeAt(now)
	for i := 0; i < 200; i++ {
		due := now
		scheds := &memSchedules{
			due: []domain.Schedule{
				{ID: "s1", TaskID: "task1", Cron: "*/5 * * * *", Timezone: "UTC", Enabled: true, NextRunAt: &due},
			},
		}
		jitter := jitterMS
		tasks := &memTasks{tasks: map[string]domain.Task{
			"task1": {ID: "task1", RunnerID: "r1", Enabled: true, Jitter: &jitter},
		}}
		execs := &memExecs{rows: map[string]domain.Execution{}}
		bundle := OrgRepos{
			Schedules:  scheds,
			Tasks:      tasks,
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
			Dispatcher: dispatch.New(dispatch.Deps{
				Registry:    testutil.LiveRegistry(domain.RunnerConnection{ID: "c1"}),
				Concurrency: memstate.NewConcurrencyChecker(nil),
				Publisher:   fakePublisher{},
				Clock:       clk,
				Logger:      slog.Default(),
			}),
			Cron:   cron.NewEvaluator(),
			Clock:  clk,
			Logger: slog.Default(),
		})
		if err := w.fireDueSchedules(context.Background(), "org1", bundle, now); err != nil {
			t.Fatalf("fire: %v", err)
		}
		got := scheds.saved["s1"]
		if got.Before(boundary) {
			t.Fatalf("next_run_at %v fired before the cron boundary %v", got, boundary)
		}
		if max := boundary.Add(jitterMS * time.Millisecond); got.After(max) {
			t.Fatalf("next_run_at %v exceeds the jitter window ceiling %v", got, max)
		}
	}
}

// TestFireDueSchedules_CatchUpPolicies exercises the missed-cron-tick policy.
// A schedule whose next_run_at fell 30 minutes behind (the scheduler or a
// needed runner was down) has 7 due */5 ticks in [11:30, 12:00]; the task's
// catch_up policy decides how many of them fire. Steady state (a single due
// tick) always fires exactly one regardless of policy.
func TestFireDueSchedules_CatchUpPolicies(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	backlog := now.Add(-30 * time.Minute) // 11:30 → */5 ticks 11:30..12:00 = 7 due

	build := func(due time.Time, catchUp domain.MissedRunPolicy, maxRuns *int) (*memExecs, *memSchedules, *Worker) {
		clk := timex.NewFakeAt(now)
		d := due
		scheds := &memSchedules{
			due: []domain.Schedule{
				{ID: "s1", TaskID: "task1", Cron: "*/5 * * * *", Timezone: "UTC", Enabled: true, NextRunAt: &d},
			},
		}
		tasks := &memTasks{tasks: map[string]domain.Task{
			"task1": {ID: "task1", RunnerID: "r1", Enabled: true, CatchUp: catchUp, MaxCatchUpRuns: maxRuns},
		}}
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
		return execs, scheds, w
	}
	max3, huge := 3, 1<<31-1
	longBacklog := now.Add(-96 * time.Hour) // 1153 ticks, past MaxCatchUpRunsCap

	cases := []struct {
		name    string
		due     time.Time
		catchUp domain.MissedRunPolicy
		maxRuns *int
		want    int
		oldest  time.Time // when set, the earliest tick that may fire
	}{
		{"latest collapses the backlog to one", backlog, domain.MissedRunLatest, nil, 1, time.Time{}},
		{"unset defaults to latest", backlog, "", nil, 1, time.Time{}},
		{"skip drops the backlog", backlog, domain.MissedRunSkip, nil, 0, time.Time{}},
		{"all fires every missed tick", backlog, domain.MissedRunAll, nil, 7, time.Time{}},
		{"all capped by max_catch_up_runs keeps the newest", backlog, domain.MissedRunAll, &max3, 3, now.Add(-10 * time.Minute)},
		{"max_catch_up_runs capped by the station", longBacklog, domain.MissedRunAll, &huge, MaxCatchUpRunsCap, now.Add(-5 * (MaxCatchUpRunsCap - 1) * time.Minute)},
		{"skip still fires the on-time tick", now, domain.MissedRunSkip, nil, 1, time.Time{}},
		{"all on a single due tick fires one", now, domain.MissedRunAll, nil, 1, time.Time{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			execs, scheds, w := build(tc.due, tc.catchUp, tc.maxRuns)
			if _, err := w.processOrg(context.Background(), "org1"); err != nil {
				t.Fatalf("processOrg: %v", err)
			}
			// Distinct idempotency keys are implied: a collision would surface
			// as ErrConflict and drop the insert, so a short count would fail here.
			if len(execs.insertedNew) != tc.want {
				t.Errorf("inserted %d executions, want %d", len(execs.insertedNew), tc.want)
			}
			for _, e := range execs.insertedNew {
				if !tc.oldest.IsZero() && *e.IdempotencyKey < scheduleIdemKey("s1", tc.oldest) {
					t.Errorf("fired %s, older than the newest %d ticks", *e.IdempotencyKey, tc.want)
				}
			}
			// next_run_at always advances past the backlog (even skip) so the
			// dropped ticks are consumed, not re-listed every pass.
			if got := scheds.saved["s1"]; got.IsZero() || !got.After(tc.due) {
				t.Errorf("next_run_at not advanced: %v", got)
			}
		})
	}
}
