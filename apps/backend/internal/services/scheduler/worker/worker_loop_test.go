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
)

// TestNextWake_TransientErrorParksShort pins that a candidate query that errors
// must park the org at the short WakeRetry horizon, not let the deadline drop
// toward the FarFutureWake idle horizon (the seeder's add-if-missing wouldn't
// pull it back).
func TestNextWake_TransientErrorParksShort(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	execs := &errEarliestExecs{}
	bundle := OrgRepos{
		Schedules:  &memSchedules{},
		Tasks:      &memTasks{},
		Runners:    &memRunners{},
		Executions: execs,
		Triggers:   &memTriggers{},
		Inserter:   &memInserter{execs: &execs.memExecs},
	}
	w := New(Deps{
		Wake: memstate.NewWakeIndex(), Concurrency: memstate.NewConcurrencyChecker(nil), Publisher: fakePublisher{},
		Repos: &memFactory{bundle: bundle},
		Dispatcher: dispatch.New(dispatch.Deps{
			Registry: liveRegistry(), Concurrency: memstate.NewConcurrencyChecker(nil),
			Publisher: fakePublisher{}, Clock: clk, Logger: slog.Default(),
		}),
		Cron: cron.NewEvaluator(), Clock: clk, Logger: slog.Default(),
	})
	got, err := w.nextWake(context.Background(), bundle, now, time.Time{})
	if err != nil {
		t.Fatalf("nextWake: %v", err)
	}
	want := now.Add(WakeRetry)
	if !got.Equal(want) {
		t.Errorf("nextWake on transient error = %v, want short retry %v (not the ~1h idle horizon)", got, want)
	}
}

// TestTick_ProcessesClaimedOrgsConcurrently pins that with claimMax>1
// a tick claims a batch and processes every org, each opened + parked exactly
// once. The fan-out is concurrent (all orgs come back from one Claim),
// so this also exercises the goroutine path under -race. A slow org no longer
// serializes the batch.
func TestTick_ProcessesClaimedOrgsConcurrently(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	orgs := []string{"org1", "org2", "org3", "org4", "org5"}
	wake := memstate.NewWakeIndex()
	for _, o := range orgs {
		_ = wake.Schedule(context.Background(), o, now.UnixMilli())
	}
	factory := &perOrgFactory{}
	w := New(Deps{
		Wake:        wake,
		Concurrency: memstate.NewConcurrencyChecker(nil),
		Publisher:   fakePublisher{},
		Repos:       factory,
		Dispatcher: dispatch.New(dispatch.Deps{
			Registry:    liveRegistry(),
			Concurrency: memstate.NewConcurrencyChecker(nil),
			Publisher:   fakePublisher{},
			Clock:       clk,
			Logger:      slog.Default(),
		}),
		Cron:     cron.NewEvaluator(),
		Clock:    clk,
		Logger:   slog.Default(),
		ClaimMax: len(orgs),
	})

	if got := w.tick(context.Background()); got != len(orgs) {
		t.Fatalf("tick claimed %d orgs, want %d", got, len(orgs))
	}

	factory.mu.Lock()
	opened := append([]string(nil), factory.opened...)
	factory.mu.Unlock()

	if len(opened) != len(orgs) {
		t.Errorf("opened %d org DBs, want %d (%v)", len(opened), len(orgs), opened)
	}
	// An idle org parks at the far-future horizon, off its claim's lease.
	for _, o := range orgs {
		if at, _ := wake.Score(o); at != now.Add(FarFutureWake).UnixMilli() {
			t.Errorf("%s not parked: score %d", o, at)
		}
	}
}

// TestRun_DrainsDueBacklogWithoutSleeping pins the drain behavior: a backlog
// of due orgs is processed claim-after-claim in one pass: sleepIdle is only
// slept when a claim comes back empty. The regression (sleeping after every
// tick) turned claimMax into a throughput ceiling and delayed a fresh
// enqueue's dispatch by minutes behind a thundering herd of rewoken orgs;
// with sleepIdle=1h here, the old loop would hang this test until timeout.
func TestRun_DrainsDueBacklogWithoutSleeping(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	orgs := []string{"org1", "org2", "org3", "org4", "org5"}
	wake := memstate.NewWakeIndex()
	for i, o := range orgs {
		_ = wake.Schedule(context.Background(), o, now.UnixMilli()-int64(len(orgs)-i))
	}
	factory := &perOrgFactory{}
	w := New(Deps{
		Wake:        wake,
		Concurrency: memstate.NewConcurrencyChecker(nil),
		Publisher:   fakePublisher{},
		Repos:       factory,
		Dispatcher: dispatch.New(dispatch.Deps{
			Registry:    liveRegistry(),
			Concurrency: memstate.NewConcurrencyChecker(nil),
			Publisher:   fakePublisher{},
			Clock:       clk,
			Logger:      slog.Default(),
		}),
		Cron:      cron.NewEvaluator(),
		Clock:     clk,
		Logger:    slog.Default(),
		SleepIdle: time.Hour, // would stall the old per-tick sleep loop
	})

