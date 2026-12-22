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
	"github.com/runwisp/station-backend/internal/testutil"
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
			Registry: testutil.LiveRegistry(), Concurrency: memstate.NewConcurrencyChecker(nil),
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
			Registry:    testutil.LiveRegistry(),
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
			Registry:    testutil.LiveRegistry(),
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

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runDone := make(chan struct{})
	go func() {
		_ = w.Run(ctx)
		close(runDone)
	}()

	// The backlog must drain without a single clock advance.
	if !waitOpened(factory, len(orgs)) {
		t.Fatal("backlog not drained, Run is sleeping between claims that returned work")
	}
	cancel()
	clk.Advance(time.Hour) // release the idle sleep so Run observes the cancel
	select {
	case <-runDone:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not exit after cancel")
	}
}

// TestRun_NudgeWakesIdleLoop pins the nudge path: with sleepIdle=1h and a
// fake clock that never advances, Nudge() must pull the loop out of its idle
// sleep into a fresh Claim. Without the nudge case in Run's select, a fresh
// enqueue waited out the remainder of sleepIdle (avg ~2.5s at the 5s
// default) before its dispatch decision.
func TestRun_NudgeWakesIdleLoop(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	wake := memstate.NewWakeIndex()
	_ = wake.Schedule(context.Background(), "org1", now.UnixMilli())
	factory := &perOrgFactory{}
	w := New(Deps{
		Wake:        wake,
		Concurrency: memstate.NewConcurrencyChecker(nil),
		Publisher:   fakePublisher{},
		Repos:       factory,
		Dispatcher: dispatch.New(dispatch.Deps{
			Registry:    testutil.LiveRegistry(),
			Concurrency: memstate.NewConcurrencyChecker(nil),
			Publisher:   fakePublisher{},
			Clock:       clk,
			Logger:      slog.Default(),
		}),
		Cron:      cron.NewEvaluator(),
		Clock:     clk,
		Logger:    slog.Default(),
		SleepIdle: time.Hour, // only a nudge (or cancel) can wake the loop
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runDone := make(chan struct{})
	go func() {
		_ = w.Run(ctx)
		close(runDone)
	}()

	// The loop processes org1 on entry, then finds nothing due and parks idle.
	if !waitOpened(factory, 1) {
		t.Fatal("no initial claim")
	}
	time.Sleep(50 * time.Millisecond) // let the loop reach its idle sleep

	_ = wake.Schedule(context.Background(), "org2", now.UnixMilli())
	w.Nudge()
	// Nudge woke the loop without any clock advance.
	if !waitOpened(factory, 2) {
		t.Fatal("nudge did not wake the idle loop")
	}

	cancel()
	select {
	case <-runDone:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not exit after cancel")
	}
}

// TestTick_ParksWithClaimLease pins the lease handshake: the lease expiry
// returned by Claim must be the CAS expectation passed to Park (Park writes
// nothing otherwise), so the org leaves its lease for its next wake.
func TestTick_ParksWithClaimLease(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	execs := &memExecs{rows: map[string]domain.Execution{}}
	bundle := OrgRepos{
		Schedules:  &memSchedules{},
		Tasks:      &memTasks{},
		Runners:    &memRunners{},
		Executions: execs,
		Triggers:   &memTriggers{},
		Inserter:   &memInserter{execs: execs},
	}
	wake := memstate.NewWakeIndex()
	_ = wake.Schedule(context.Background(), "org1", now.UnixMilli())
	w := New(Deps{
		Wake:        wake,
		Concurrency: memstate.NewConcurrencyChecker(nil),
		Publisher:   fakePublisher{},
		Repos:       &memFactory{bundle: bundle},
		Dispatcher: dispatch.New(dispatch.Deps{
			Registry:    testutil.LiveRegistry(),
			Concurrency: memstate.NewConcurrencyChecker(nil),
			Publisher:   fakePublisher{},
			Clock:       clk,
			Logger:      slog.Default(),
		}),
		Cron:   cron.NewEvaluator(),
		Clock:  clk,
		Logger: slog.Default(),
	})
	if n := w.tick(context.Background()); n != 1 {
		t.Fatalf("tick claimed %d orgs, want 1", n)
	}
	if at, _ := wake.Score("org1"); at != now.Add(FarFutureWake).UnixMilli() {
		t.Errorf("org1 score = %d, want it parked at its next wake %d", at, now.Add(FarFutureWake).UnixMilli())
	}
}
