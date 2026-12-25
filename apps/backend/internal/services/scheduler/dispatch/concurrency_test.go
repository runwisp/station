package dispatch

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/services/scheduler/terminalize"
	"github.com/runwisp/station-backend/internal/services/scheduler/timeouts"
	"github.com/runwisp/station-backend/internal/testutil"
	"github.com/runwisp/station-backend/internal/testutil/pubrec"
)

func TestDecide_ConcurrencySkip(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	reg := testutil.LiveRegistry(domain.RunnerConnection{ID: "c1"})
	conc := atLimit()
	pub := &pubrec.Publisher{}
	repo := &fakeRepo{triggers: []domain.TaskTrigger{
		{SourceTaskID: "t1", TargetTaskID: "after", Condition: domain.TaskTriggerAlways},
		{SourceTaskID: "t1", TargetTaskID: "onSuccess", Condition: domain.TaskTriggerOnSuccess},
	}}
	d := newDispatcher(reg, conc, pub, clk)

	task := domain.Task{ID: "t1", Enabled: true, ConcurrencyLimit: &one, ConcurrencyBehavior: domain.ConcurrencyBehaviorSkip}
	got, err := d.Decide(context.Background(), repo, fakeInserter{repo: repo}, "org1", domain.Execution{ID: "x1", TaskID: "t1"}, task, domain.Runner{ID: "r1"}, PostEffectsRepos{Tasks: repo, Triggers: repo})
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if got != DecisionSkipConcurrency {
		t.Errorf("got %v want %v", got, DecisionSkipConcurrency)
	}
	if len(repo.skipped) != 1 {
		t.Errorf("skipped=%v", repo.skipped)
	}
	// The run finished, any way: what is triggered regardless still starts.
	if len(repo.inserted) != 1 || repo.inserted[0].TaskID != "after" {
		t.Errorf("triggered %+v, want one run of after", repo.inserted)
	}
}

// A queued run whose task went out of sync, or a queued cron or trigger-chain
// run whose task was disabled, is ended as skipped/task-disabled, online
// runner or not, and never claims a slot.
func TestDecide_TaskCannotStartRunsSkips(t *testing.T) {
	cron := domain.Execution{ID: "x1", TriggeredBy: domain.TriggerCodeSchedule}
	for _, tc := range []struct {
		task domain.Task
		exec domain.Execution
	}{
		{domain.Task{ID: "t1"}, cron},
		{domain.Task{ID: "t1"}, domain.Execution{ID: "x1", TriggeredBy: domain.TriggerCodeSuccess}},
		{domain.Task{ID: "t1", Enabled: true, DeletedAt: &time.Time{}}, domain.Execution{ID: "x1", TriggeredBy: domain.TriggerCodeManual}},
	} {
		clk := timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
		reg := testutil.LiveRegistry(domain.RunnerConnection{ID: "c1"})
		conc := memstate.NewConcurrencyChecker(nil)
		repo := &fakeRepo{}
		d := newDispatcher(reg, conc, &pubrec.Publisher{}, clk)
		got, err := d.Decide(context.Background(), repo, fakeInserter{repo: repo}, "org1", tc.exec, tc.task, domain.Runner{ID: "r1"}, PostEffectsRepos{})
		if err != nil || got != DecisionSkipTaskDisabled {
			t.Fatalf("%+v: got %v, %v want %v", tc, got, err, DecisionSkipTaskDisabled)
		}
		if len(repo.skipped) != 1 || len(repo.dispatched) != 0 || held(conc) != 0 {
			t.Errorf("%+v: skipped=%v dispatched=%v held=%d", tc, repo.skipped, repo.dispatched, held(conc))
		}
	}
}

// A disabled task's queued manual run and a retry of its cron run still start.
func TestDecide_DisabledTaskRunsManualAndRetry(t *testing.T) {
	for _, exec := range []domain.Execution{
		{ID: "x1", TriggeredBy: domain.TriggerCodeManual},
		{ID: "x1", TriggeredBy: domain.TriggerCodeSchedule, RetryAttempt: 1},
	} {
		clk := timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
		reg := testutil.LiveRegistry(domain.RunnerConnection{ID: "c1"})
		conc := memstate.NewConcurrencyChecker(nil)
		repo := &fakeRepo{}
		d := newDispatcher(reg, conc, &pubrec.Publisher{}, clk)
		got, err := d.Decide(context.Background(), repo, fakeInserter{repo: repo}, "org1", exec, domain.Task{ID: "t1"}, domain.Runner{ID: "r1", Enabled: true}, PostEffectsRepos{})
		if err != nil || got != DecisionDispatch {
			t.Fatalf("%+v: got %v, %v want %v", exec, got, err, DecisionDispatch)
		}
	}
}

// A concurrencyBehavior=skip overflow raises run.queue_full, keyed so repeated
// skips of the same task coalesce (same kind, task, and end reason).
func TestDecide_ConcurrencySkip_RaisesQueueFull(t *testing.T) {
	clk := timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	reg := testutil.LiveRegistry(domain.RunnerConnection{ID: "c1"})
	pub := &pubrec.Publisher{}
	repo := &fakeRepo{}
	d := newDispatcher(reg, atLimit(), pub, clk)

	task := domain.Task{ID: "t1", Enabled: true, Name: "nightly", ConcurrencyLimit: &one, ConcurrencyBehavior: domain.ConcurrencyBehaviorSkip}
	if _, err := d.Decide(context.Background(), repo, fakeInserter{repo: repo}, "org1", domain.Execution{ID: "x1"}, task, domain.Runner{ID: "r1"}, PostEffectsRepos{Tasks: repo, Triggers: repo}); err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if raised := pubrec.Payloads[msg.NotificationRaisedEvent](pub); len(raised) != 1 {
		t.Fatalf("raised = %+v, want 1 run.queue_full", raised)
	}
	got := pubrec.Payloads[msg.NotificationRaisedEvent](pub)[0]
	if got.Kind != string(domain.KindRunQueueFull) || got.TaskName != "nightly" || got.ExecutionID != "x1" ||
		got.RunnerID != "r1" || got.EndReason != string(domain.EndReasonConcurrencyLimit) || got.OrgID != "org1" {
		t.Errorf("raised event = %+v", got)
	}
}

// queue / terminate overflow is not a skip: no run.queue_full.
func TestDecide_ConcurrencyQueue_DoesNotRaiseQueueFull(t *testing.T) {
	clk := timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	reg := testutil.LiveRegistry(domain.RunnerConnection{ID: "c1"})
	pub := &pubrec.Publisher{}
	repo := &fakeRepo{}
	d := newDispatcher(reg, atLimit(), pub, clk)

	task := domain.Task{ID: "t1", Enabled: true, ConcurrencyLimit: &one, ConcurrencyBehavior: domain.ConcurrencyBehaviorQueue}
	if _, err := d.Decide(context.Background(), repo, fakeInserter{repo: repo}, "org1", domain.Execution{ID: "x1"}, task, domain.Runner{ID: "r1"}, PostEffectsRepos{}); err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if raised := pubrec.Payloads[msg.NotificationRaisedEvent](pub); len(raised) != 0 {
		t.Fatalf("raised = %+v, want none", raised)
	}
}

// TestDecide_ConcurrencyTerminate pins terminate: the oldest running sibling
// is asked to stop (once, even as later pendings of the task arrive) and the
// pending row is parked until the sibling's terminal rewinds it. It used to
// leave the row due and untouched, so the org re-woke every second forever.
func TestDecide_ConcurrencyTerminate(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	reg := testutil.LiveRegistry(domain.RunnerConnection{ID: "c1"})
	conc := atLimit()
	stops := &pubrec.Publisher{}
	conn := "c1"
	repo := &fakeRepo{terminateCandidate: &domain.Execution{
		ID: "old", TaskID: "t1", RunnerID: "r1", Status: domain.ExecutionStatusRunning, RunnerConnectionID: &conn,
	}}
	d := New(Deps{
		Registry:     reg,
		Concurrency:  conc,
		Terminalizer: terminalize.New(terminalize.Deps{Concurrency: conc, Stops: stops, Clock: clk, Logger: slog.Default()}),
		Clock:        clk,
		Logger:       slog.Default(),
	})

	task := domain.Task{ID: "t1", Enabled: true, RunnerID: "r1", ConcurrencyLimit: &one, ConcurrencyBehavior: domain.ConcurrencyBehaviorTerminate}
	for _, id := range []string{"x1", "x2"} {
		got, err := d.Decide(context.Background(), repo, fakeInserter{repo: repo}, "org1", domain.Execution{ID: id, TaskID: "t1", RunnerID: "r1"}, task, domain.Runner{ID: "r1"}, PostEffectsRepos{})
		if err != nil {
			t.Fatalf("Decide %s: %v", id, err)
		}
		if got != DecisionDeferQueue {
			t.Errorf("Decide %s = %v want %v", id, got, DecisionDeferQueue)
		}
	}
	cmds := pubrec.Payloads[msg.ExecutionStopCmd](stops)
	if len(repo.stopping) != 1 || repo.stopping[0] != "old" || len(cmds) != 1 || cmds[0].ExecutionID != "old" {
		t.Fatalf("stopping=%v stop cmds=%+v, want the oldest sibling stopped once", repo.stopping, cmds)
	}
	if want := timeouts.StopDeadline(now, nil); !repo.stopDeadline.Equal(want) {
		t.Errorf("stop deadline=%v want %v", repo.stopDeadline, want)
	}
	// Parked, not left due: the next wake is the fallback (or the sibling's
	// terminal rewind), never the 1 s floor.
	if repo.deferredQueue != 2 || !repo.lastDispatchAfter.After(now) {
		t.Errorf("deferredQueue=%d dispatchAfter=%v, want both rows parked past now", repo.deferredQueue, repo.lastDispatchAfter)
	}
	if len(repo.dispatched) != 0 {
		t.Errorf("dispatched without a slot: %v", repo.dispatched)
	}
}

func TestDecide_ConcurrencyQueueBackoff(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	reg := testutil.LiveRegistry(domain.RunnerConnection{ID: "c1"})
	conc := atLimit()
	pub := &pubrec.Publisher{}
	repo := &fakeRepo{}
	d := newDispatcher(reg, conc, pub, clk)

	task := domain.Task{ID: "t1", Enabled: true, ConcurrencyLimit: &one, ConcurrencyBehavior: domain.ConcurrencyBehaviorQueue}
	got, err := d.Decide(context.Background(), repo, fakeInserter{repo: repo}, "org1", domain.Execution{ID: "x1"}, task, domain.Runner{ID: "r1"}, PostEffectsRepos{})
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if got != DecisionDeferQueue {
		t.Errorf("got %v want %v", got, DecisionDeferQueue)
	}
	wantNext := now.Add(QueueFallback)
	if !repo.lastDispatchAfter.Equal(wantNext) {
		t.Errorf("dispatchAfter=%v want %v", repo.lastDispatchAfter, wantNext)
	}
	// Queue-wait must NOT bump dispatch_attempts, otherwise a run waiting
	// behind a long-running sibling gets reaped as abandoned after MaxAttempts
	// cycles even though the runner is healthy.
	if repo.incremented != 0 {
		t.Errorf("dispatch_attempts incremented %d times on queue backoff, want 0", repo.incremented)
	}
	if repo.deferredQueue != 1 {
		t.Errorf("deferredQueue=%d want 1", repo.deferredQueue)
	}
}

// TestDecide_QueueDeferralRecordsOneEvent: a row re-deferred while it waits
// (fallback lapses, a rewind that lost the slot) gets one timeline entry, not
// one per deferral.
func TestDecide_QueueDeferralRecordsOneEvent(t *testing.T) {
	clk := timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	reg := testutil.LiveRegistry(domain.RunnerConnection{ID: "c1"})
	repo := &fakeRepo{}
	d := newDispatcher(reg, atLimit(), &pubrec.Publisher{}, clk)
	task := domain.Task{ID: "t1", Enabled: true, ConcurrencyLimit: &one, ConcurrencyBehavior: domain.ConcurrencyBehaviorQueue}

	for range 3 {
		// Reload the row as the worker would: queued_at set after the first defer.
		exec := domain.Execution{ID: "x1", QueuedAt: repo.queuedAt}
		if got, err := d.Decide(context.Background(), repo, fakeInserter{repo: repo}, "org1", exec, task, domain.Runner{ID: "r1"}, PostEffectsRepos{}); err != nil || got != DecisionDeferQueue {
			t.Fatalf("Decide = %v, %v", got, err)
		}
		clk.Advance(QueueFallback)
	}
	if repo.deferredQueue != 3 {
		t.Errorf("deferredQueue=%d want 3", repo.deferredQueue)
	}
	if len(repo.events) != 1 || repo.events[0].Kind != domain.ExecutionEventDeferredQueue {
		t.Errorf("events=%+v want exactly one deferred-queue", repo.events)
	}
}
