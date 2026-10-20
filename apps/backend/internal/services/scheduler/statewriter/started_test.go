package statewriter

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
)

type raisedCapture struct{ events []msg.NotificationRaisedEvent }

func (r *raisedCapture) Publish(_ context.Context, _ string, payload any) error {
	if ev, ok := payload.(msg.NotificationRaisedEvent); ok {
		r.events = append(r.events, ev)
	}
	return nil
}

func newWriterWithNotifier(f *customFactory, n *raisedCapture) *Writer {
	clk := timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	return New(Deps{
		Repos:        f,
		Concurrency:  memstate.NewConcurrencyChecker(nil),
		Wake:         memstate.NewWakeIndex(),
		Terminalizer: terminalize.New(terminalize.Deps{Concurrency: memstate.NewConcurrencyChecker(nil), Notifier: n, Clock: clk, Logger: slog.Default()}),
		Clock:        clk,
		Logger:       slog.Default(),
	})
}

func runningUpdate() msg.ExecutionUpdateEvent {
	return msg.ExecutionUpdateEvent{OrgID: "org1", ExecutionID: "p1", Status: string(domain.ExecutionStatusRunning)}
}

// The dispatched -> running transition raises run.started exactly once; a
// repeat running update (reconnect snapshot) loses the guarded UPDATE and must
// not raise again.
func TestHandle_RunningUpdate_RaisesRunStartedOnce(t *testing.T) {
	exec := &testExecRepo{
		parent: domain.Execution{ID: "p1", TaskID: "task1", RunnerID: "r1", Status: domain.ExecutionStatusDispatched},
	}
	tasks := &multiTaskRepo{tasks: map[string]domain.Task{"task1": {ID: "task1", Name: "nightly", RunnerID: "r1"}}}
	n := &raisedCapture{}
	w := newWriterWithNotifier(&customFactory{exec: exec, task: tasks, trigger: &testTriggerRepo{}}, n)

	if err := w.handle(context.Background(), runningUpdate()); err != nil {
		t.Fatalf("handle: %v", err)
	}
	if err := w.handle(context.Background(), runningUpdate()); err != nil {
		t.Fatalf("handle repeat: %v", err)
	}
	if len(n.events) != 1 {
		t.Fatalf("raised %d events, want exactly 1 run.started: %+v", len(n.events), n.events)
	}
	got := n.events[0]
	if got.Kind != string(domain.KindRunStarted) || got.TaskName != "nightly" || got.TaskID != "task1" ||
		got.ExecutionID != "p1" || got.RunnerID != "r1" || got.OrgID != "org1" {
		t.Errorf("event = %+v", got)
	}
	if got.EventID == "" {
		t.Error("run.started needs its own EventID so it does not share a dedup marker with the terminal event")
	}
}

// A deleted task degrades to an empty name instead of dropping the event.
func TestHandle_RunningUpdate_RunStartedSurvivesDeletedTask(t *testing.T) {
	exec := &testExecRepo{
		parent: domain.Execution{ID: "p1", TaskID: "gone", RunnerID: "r1", Status: domain.ExecutionStatusDispatched},
	}
	n := &raisedCapture{}
	w := newWriterWithNotifier(&customFactory{exec: exec, task: &multiTaskRepo{}, trigger: &testTriggerRepo{}}, n)
	if err := w.handle(context.Background(), runningUpdate()); err != nil {
		t.Fatalf("handle: %v", err)
	}
	if len(n.events) != 1 || n.events[0].TaskName != "" {
		t.Fatalf("events = %+v", n.events)
	}
}

// An org with no enabled notification route raises nothing: run.started skips
// its execution + task reads, and a terminal skips the publish.
func TestHandle_NoRoutesRaisesNothing(t *testing.T) {
	tasks := &multiTaskRepo{tasks: map[string]domain.Task{"task1": {ID: "task1", RunnerID: "r1"}}, noRoutes: true}
	n := &raisedCapture{}
	running := &testExecRepo{
		parent: domain.Execution{ID: "p1", TaskID: "task1", RunnerID: "r1", Status: domain.ExecutionStatusDispatched},
	}
	w := newWriterWithNotifier(&customFactory{exec: running, task: tasks, trigger: &testTriggerRepo{}}, n)
	if err := w.handle(context.Background(), runningUpdate()); err != nil {
		t.Fatalf("handle running: %v", err)
	}
	if tasks.reads != 0 {
		t.Fatalf("run.started read the task %d times without routes", tasks.reads)
	}

	finished := &testExecRepo{
		parent: domain.Execution{ID: "p1", TaskID: "task1", RunnerID: "r1", Status: domain.ExecutionStatusRunning},
	}
	w = newWriterWithNotifier(&customFactory{exec: finished, task: tasks, trigger: &testTriggerRepo{}}, n)
	if err := w.handle(context.Background(), msg.ExecutionUpdateEvent{
		OrgID: "org1", ExecutionID: "p1", Status: string(domain.ExecutionStatusErr),
	}); err != nil {
		t.Fatalf("handle terminal: %v", err)
	}
	if len(finished.terminal) != 1 {
		t.Fatalf("terminal not applied: %v", finished.terminal)
	}
	if len(n.events) != 0 {
		t.Fatalf("raised %+v without routes", n.events)
	}
}
