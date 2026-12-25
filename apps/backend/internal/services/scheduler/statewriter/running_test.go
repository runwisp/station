package statewriter

import (
	"context"
	"testing"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/testutil/pubrec"
)

func TestHandle_RunningUpdate_MarksRunning(t *testing.T) {
	exec := &testExecRepo{
		parent: domain.Execution{ID: "p1", TaskID: "task1", RunnerID: "r1", Status: domain.ExecutionStatusDispatched},
	}
	w := newWriter(&customFactory{exec: exec, task: &multiTaskRepo{}, trigger: &testTriggerRepo{}}, memstate.NewConcurrencyChecker(nil), memstate.NewWakeIndex())
	if err := w.handle(context.Background(), msg.ExecutionUpdateEvent{
		OrgID:       "org1",
		ExecutionID: "p1",
		Status:      string(domain.ExecutionStatusRunning),
	}); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if len(exec.running) != 1 {
		t.Errorf("running transitions: %v", exec.running)
	}
	if len(exec.terminal) != 0 {
		t.Errorf("running update must not write terminal: %v", exec.terminal)
	}
	if len(exec.events) != 0 {
		t.Errorf("running is synthesized on read, not stored: %+v", exec.events)
	}
}

// crashedParentWithRetry builds a parent the disconnect consumer crashed
// (connection-lost) plus the pending retry child it spawned: the zombie
// fixture.
func crashedParentWithRetry() *testExecRepo {
	parentID := "p1"
	reason := domain.EndReasonConnectionLost
	return &testExecRepo{
		parent: domain.Execution{
			ID: parentID, TaskID: "task1", RunnerID: "r1",
			Status: domain.ExecutionStatusCrashed, EndReason: &reason,
		},
		pendingChild: &domain.Execution{
			ID: "p1-retry", TaskID: "task1", RunnerID: "r1",
			Status: domain.ExecutionStatusPending, RetryAttempt: 1,
			RetryOfExecutionID: &parentID,
		},
	}
}

// TestHandle_RunningUpdate_ZombieCancelsRetry pins the zombie case: a daemon keeps
// reporting a run the scheduler crashed (connection-lost) and retried. The
// crashed row is NOT resurrected, but its pending retry child is skipped
// (superseded) so the task never runs twice, and skipped exactly once across
// redeliveries.
func TestHandle_RunningUpdate_ZombieCancelsRetry(t *testing.T) {
	exec := crashedParentWithRetry()
	w := newWriter(&customFactory{exec: exec, task: &multiTaskRepo{}, trigger: &testTriggerRepo{}}, memstate.NewConcurrencyChecker(nil), memstate.NewWakeIndex())

	running := msg.ExecutionUpdateEvent{OrgID: "org1", ExecutionID: "p1", Status: string(domain.ExecutionStatusRunning)}
	if err := w.handle(context.Background(), running); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	// Crashed row must stay crashed, never resurrected to running.
	if len(exec.running) != 0 {
		t.Errorf("zombie must not flip the crashed parent to running: %v", exec.running)
	}
	if len(exec.skipped) != 1 {
		t.Fatalf("skipped=%v want exactly one (the retry child)", exec.skipped)
	}
	if exec.skipped[0].id != "p1-retry" || exec.skipped[0].reason != domain.EndReasonSuperseded {
		t.Errorf("skip=%+v want {p1-retry superseded}", exec.skipped[0])
	}
	// Redelivery: the child is now skip, so FindPendingRetryChild returns
	// nothing: no second skip.
	if err := w.handle(context.Background(), running); err != nil {
		t.Fatalf("Handle (redelivery): %v", err)
	}
	if len(exec.skipped) != 1 {
		t.Errorf("redelivery skipped the child again: %v", exec.skipped)
	}
}

// A running report the dead connection sent before it died, delivered late by
// a backed-up queue, says nothing about the run now: the retry stays. The same
// report by the daemon's new connection still cancels it.
func TestHandle_RunningUpdate_StaleReportFromLostConnKeepsRetry(t *testing.T) {
	exec := crashedParentWithRetry()
	dead := "c-dead"
	exec.parent.RunnerConnectionID = &dead
	w := newWriter(&customFactory{exec: exec, task: &multiTaskRepo{}, trigger: &testTriggerRepo{}}, memstate.NewConcurrencyChecker(nil), memstate.NewWakeIndex())

	running := msg.ExecutionUpdateEvent{OrgID: "org1", ExecutionID: "p1", Status: string(domain.ExecutionStatusRunning), ConnectionID: dead, Seq: 4}
	if err := w.handle(context.Background(), running); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if len(exec.skipped) != 0 {
		t.Fatalf("stale report cancelled the retry: %v", exec.skipped)
	}
	running.ConnectionID = "c-new"
	if err := w.handle(context.Background(), running); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if len(exec.skipped) != 1 {
		t.Fatalf("report from the new connection must cancel the retry: %v", exec.skipped)
	}
}

// TestHandle_RunningUpdate_NoZombieCancelForGenuineCrash guards the negative:
// a crash for any reason but connection-lost (here a reaped dispatch) spawned
// no live run, so a stray running update must not cancel its retry.
func TestHandle_RunningUpdate_NoZombieCancelForGenuineCrash(t *testing.T) {
	parentID := "p1"
	reason := domain.EndReasonAbandoned
	exec := &testExecRepo{
		parent: domain.Execution{
			ID: parentID, TaskID: "task1", RunnerID: "r1",
			Status: domain.ExecutionStatusCrashed, EndReason: &reason,
		},
		pendingChild: &domain.Execution{
			ID: "p1-retry", Status: domain.ExecutionStatusPending, RetryOfExecutionID: &parentID,
		},
	}
	w := newWriter(&customFactory{exec: exec, task: &multiTaskRepo{}, trigger: &testTriggerRepo{}}, memstate.NewConcurrencyChecker(nil), memstate.NewWakeIndex())
	if err := w.handle(context.Background(), msg.ExecutionUpdateEvent{
		OrgID: "org1", ExecutionID: "p1", Status: string(domain.ExecutionStatusRunning),
	}); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if len(exec.skipped) != 0 {
		t.Errorf("genuine crash must not zombie-cancel: %v", exec.skipped)
	}
}

func TestHandle_AckEvent(t *testing.T) {
	exec := &testExecRepo{
		parent: domain.Execution{ID: "p1", Status: domain.ExecutionStatusDispatched},
	}
	w := newWriter(&customFactory{exec: exec, task: &multiTaskRepo{}, trigger: &testTriggerRepo{}}, memstate.NewConcurrencyChecker(nil), memstate.NewWakeIndex())
	if err := w.handle(context.Background(), msg.ExecutionUpdateEvent{
		OrgID:       "org1",
		ExecutionID: "p1",
		DaemonAck:   true,
	}); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if len(exec.acked) != 1 {
		t.Errorf("acked: %v", exec.acked)
	}
	if len(exec.events) != 0 {
		t.Errorf("daemon-acked is synthesized on read, not stored: %+v", exec.events)
	}
}

func TestHandle_StoppingEvent(t *testing.T) {
	exec := &testExecRepo{
		parent: domain.Execution{ID: "p1", Status: domain.ExecutionStatusRunning},
	}
	wake := memstate.NewWakeIndex()
	w := newWriter(&customFactory{exec: exec, task: &multiTaskRepo{}, trigger: &testTriggerRepo{}}, memstate.NewConcurrencyChecker(nil), wake)
	if err := w.handle(context.Background(), msg.ExecutionUpdateEvent{
		OrgID:       "org1",
		ExecutionID: "p1",
		Status:      string(domain.ExecutionStatusStopping),
	}); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if len(exec.stopping) != 1 {
		t.Errorf("stopping: %v", exec.stopping)
	}
	if !exec.hasEvent(domain.ExecutionEventStopRequested) {
		t.Errorf("missing stop-requested timeline event: %+v", exec.events)
	}
	// The stop deadline must wake the sweep.
	if _, ok := wake.Score("org1"); !ok {
		t.Error("the stop deadline did not bump the wake")
	}
}

// TestHandle_StoppingPendingEndsWithoutDaemon pins the pending stop: the row
// never reached a runner, so the scheduler ends it stopped/manual-stop itself.
// No stop cmd (the daemon would answer not_found and the row would
// end err/rejected), and a user's stop runs no retry or alert, only what is
// triggered however the run finishes, as a stop after the start does.
func TestHandle_StoppingPendingEndsWithoutDaemon(t *testing.T) {
	exec := &testExecRepo{parent: domain.Execution{ID: "p1", TaskID: "task1", RunnerID: "r1", Status: domain.ExecutionStatusPending}}
	maxRetries := 3
	tasks := &multiTaskRepo{tasks: map[string]domain.Task{
		"task1": {ID: "task1", RunnerID: "r1", Enabled: true, RestartPolicy: domain.RestartAlways, MaxRetries: &maxRetries},
		"task2": {ID: "task2", RunnerID: "r1", Enabled: true},
		"task3": {ID: "task3", RunnerID: "r1", Enabled: true},
	}}
	trs := &testTriggerRepo{rows: []domain.TaskTrigger{
		{SourceTaskID: "task1", TargetTaskID: "task2", Condition: domain.TaskTriggerAlways},
		{SourceTaskID: "task1", TargetTaskID: "task3", Condition: domain.TaskTriggerOnFailure},
	}}
	stops, alerts, updates := &pubrec.Publisher{}, &pubrec.Publisher{}, &pubrec.Publisher{}
	w := newStopWriter(exec, tasks, trs, stops, alerts, updates)

	if err := w.handle(context.Background(), msg.ExecutionUpdateEvent{
		OrgID: "org1", ExecutionID: "p1", Status: string(domain.ExecutionStatusStopping),
	}); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if exec.parent.Status != domain.ExecutionStatusStopped || len(exec.skipped) != 1 || exec.skipped[0].reason != domain.EndReasonManualStop {
		t.Fatalf("status=%s skipped=%+v, want stopped/manual-stop", exec.parent.Status, exec.skipped)
	}
	if len(stops.Events()) != 0 || len(exec.stopping) != 0 {
		t.Errorf("pending stop reached the runner: stops=%+v stopping=%v", stops.Events(), exec.stopping)
	}
	if len(exec.inserted) != 1 || exec.inserted[0].TaskID != "task2" || len(alerts.Events()) != 0 {
		t.Errorf("pending stop: inserted=%+v alerts=%+v, want a run of task2 only", exec.inserted, alerts.Events())
	}
	if !exec.hasEvent(domain.ExecutionEventTerminal) {
		t.Errorf("missing terminal timeline event: %+v", exec.events)
	}
	if len(updates.Events()) != 1 {
		t.Fatalf("synthesized updates=%+v want 1", updates.Events())
	}
	if ev := updates.Events()[0].Payload.(msg.ExecutionUpdateEvent); ev.Status != string(domain.ExecutionStatusStopped) || !ev.Reconciled {
		t.Errorf("synthesized update=%+v want stopped/reconciled", ev)
	}
}

// TestHandle_StoppingAfterDispatchSendsStop is the race variant: the
// dispatcher claimed the row first, so the pending guard loses and the row
// moves to stopping, with exactly one stop cmd addressed to the dispatch's
// connection even when the intent is delivered twice.
func TestHandle_StoppingAfterDispatchSendsStop(t *testing.T) {
	conn := "conn-1"
	exec := &testExecRepo{parent: domain.Execution{
		ID: "p1", TaskID: "task1", RunnerID: "r1", Status: domain.ExecutionStatusDispatched, RunnerConnectionID: &conn,
	}}
	stops := &pubrec.Publisher{}
	w := newStopWriter(exec, &multiTaskRepo{}, &testTriggerRepo{}, stops, &pubrec.Publisher{}, &pubrec.Publisher{})
	ev := msg.ExecutionUpdateEvent{OrgID: "org1", ExecutionID: "p1", Status: string(domain.ExecutionStatusStopping), EndReason: "user-cancelled"}
	for range 2 {
		if err := w.handle(context.Background(), ev); err != nil {
			t.Fatalf("Handle: %v", err)
		}
	}
	if exec.parent.Status != domain.ExecutionStatusStopping || len(exec.stopping) != 1 {
		t.Fatalf("status=%s stopping=%v, want one stopping transition", exec.parent.Status, exec.stopping)
	}
	if len(stops.Events()) != 1 {
		t.Fatalf("stop cmds=%+v want 1", stops.Events())
	}
	cmd := stops.Events()[0].Payload.(msg.ExecutionStopCmd)
	if cmd.ExecutionID != "p1" || cmd.RunnerID != "r1" || cmd.ConnectionID != conn || cmd.Reason != "user-cancelled" {
		t.Errorf("stop cmd=%+v", cmd)
	}
}
