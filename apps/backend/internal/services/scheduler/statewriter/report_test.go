package statewriter

import (
	"context"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/eventbus"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/wire"
)

// TestHandleReport_QueuedTerminalIdempotent pins that the queued
// terminal-report copy applies the terminal transition exactly once even on
// queue redelivery (and converges with a best-effort update that already won).
func TestHandleReport_QueuedTerminalIdempotent(t *testing.T) {
	exec := &testExecRepo{
		parent: domain.Execution{ID: "p1", TaskID: "task1", RunnerID: "r1", Status: domain.ExecutionStatusRunning},
	}
	// Two slots held: a double release would free both.
	conc := slotsHeld("r1", "task1", 2)
	w := newWriter(&customFactory{exec: exec, task: &multiTaskRepo{}, trigger: &testTriggerRepo{}}, conc, memstate.NewWakeIndex())

	data, err := wire.Encode(msg.ExecutionUpdateEvent{
		OrgID:       "org1",
		ExecutionID: "p1",
		Status:      string(domain.ExecutionStatusOK),
	})
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	// First delivery wins the guarded transition.
	if err := w.HandleReport(context.Background(), data); err != nil {
		t.Fatalf("HandleReport: %v", err)
	}
	// Redelivery (or the best-effort update arriving second) is a no-op: ack, no
	// re-terminalize, no double slot release.
	if err := w.HandleReport(context.Background(), data); err != nil {
		t.Fatalf("HandleReport (redelivery): %v", err)
	}
	if len(exec.terminal) != 1 || exec.terminal[0] != domain.ExecutionStatusOK {
		t.Errorf("terminal applied %v want exactly one OK", exec.terminal)
	}
	if n := held(conc, "r1", "task1"); n != 1 {
		t.Errorf("held=%d want 1 (slot released once)", n)
	}
}

// TestHandleReport_DropsAck asserts the report queue consumer ignores an ack
// (defensive: acks never ride the queue; the ack deadline sweep covers them).
func TestHandleReport_DropsAck(t *testing.T) {
	exec := &testExecRepo{
		parent: domain.Execution{ID: "p1", Status: domain.ExecutionStatusDispatched},
	}
	w := newWriter(&customFactory{exec: exec, task: &multiTaskRepo{}, trigger: &testTriggerRepo{}}, memstate.NewConcurrencyChecker(nil), memstate.NewWakeIndex())
	data, err := wire.Encode(msg.ExecutionUpdateEvent{OrgID: "org1", ExecutionID: "p1", DaemonAck: true})
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if err := w.HandleReport(context.Background(), data); err != nil {
		t.Fatalf("HandleReport: %v", err)
	}
	if len(exec.acked) != 0 {
		t.Errorf("queued ack must be dropped: acked=%v", exec.acked)
	}
}

// TestHandleReport_QueuedStoppingApplies pins that the API's stopping intent
// lands through the queued copy alone (its best-effort twin may be dropped),
// and that the duplicate is a no-op.
func TestHandleReport_QueuedStoppingApplies(t *testing.T) {
	exec := &testExecRepo{
		parent: domain.Execution{ID: "p1", Status: domain.ExecutionStatusRunning},
	}
	w := newWriter(&customFactory{exec: exec, task: &multiTaskRepo{}, trigger: &testTriggerRepo{}}, memstate.NewConcurrencyChecker(nil), memstate.NewWakeIndex())
	data, err := wire.Encode(msg.ExecutionUpdateEvent{OrgID: "org1", ExecutionID: "p1", Status: string(domain.ExecutionStatusStopping)})
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	for range 2 {
		if err := w.HandleReport(context.Background(), data); err != nil {
			t.Fatalf("HandleReport: %v", err)
		}
	}
	if len(exec.stopping) != 1 || exec.parent.Status != domain.ExecutionStatusStopping {
		t.Errorf("stopping=%v status=%s, want exactly one stopping transition", exec.stopping, exec.parent.Status)
	}
}

// TestSubscribe_LogTopicsNeverReachHandler pins the subscription filters: the
// live-log and log-response topics share the events.execution prefix, and a
// burst of them must not occupy the state mailbox (a full one drops acks,
// running, stopping and diagnostics).
func TestSubscribe_LogTopicsNeverReachHandler(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	bus := eventbus.Open(slog.Default())
	defer bus.Close()
	sub := &recordingSub{bus: bus}
	exec := &testExecRepo{parent: domain.Execution{ID: "p1", Status: domain.ExecutionStatusDispatched}}
	w := newWriter(&customFactory{exec: exec, task: &multiTaskRepo{}, trigger: &testTriggerRepo{}}, memstate.NewConcurrencyChecker(nil), memstate.NewWakeIndex())
	if err := w.Subscribe(ctx, sub); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}

	pub := bus.Publisher()
	for _, topic := range []string{
		msg.TopicExecutionLog,
		msg.TopicExecutionLogResponse("req-1"),
		msg.TopicExecutionLogSearchResponse("req-2"),
	} {
		if err := pub.Publish(ctx, topic, msg.ExecutionUpdateEvent{OrgID: "org1", ExecutionID: "p1"}); err != nil {
			t.Fatalf("publish %s: %v", topic, err)
		}
	}
	update := msg.TopicExecutionUpdate("org1", "p1")
	diagnostic := msg.TopicExecutionDiagnostic("org1", "")
	if err := pub.Publish(ctx, update, msg.ExecutionUpdateEvent{OrgID: "org1", ExecutionID: "p1", DaemonAck: true}); err != nil {
		t.Fatalf("publish update: %v", err)
	}
	if err := pub.Publish(ctx, diagnostic, msg.ExecutionDiagnosticEvent{OrgID: "org1", Code: "X"}); err != nil {
		t.Fatalf("publish diagnostic: %v", err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for len(sub.seen()) < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	got := sub.seen()
	slices.Sort(got)
	want := []string{diagnostic, update}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("handled topics=%v want only %v", got, want)
	}
	if len(exec.acked) != 1 {
		t.Errorf("ack not applied: %v", exec.acked)
	}
}

func TestHandleDiagnostic_FatalRejects(t *testing.T) {
	exec := &testExecRepo{
		parent: domain.Execution{ID: "p1", TaskID: "task1", RunnerID: "r1", Status: domain.ExecutionStatusDispatched},
	}
	conc := slotsHeld("r1", "task1", 1)
	w := newWriter(&customFactory{exec: exec, task: &multiTaskRepo{}, trigger: &testTriggerRepo{}}, conc, memstate.NewWakeIndex())
	if err := w.handleDiagnostic(context.Background(), msg.ExecutionDiagnosticEvent{
		OrgID:       "org1",
		ExecutionID: "p1",
		Code:        "VALIDATION_ERROR",
		Message:     "bad script",
		Fatal:       true,
	}); err != nil {
		t.Fatalf("handleDiagnostic: %v", err)
	}
	if len(exec.terminal) != 1 || exec.terminal[0] != domain.ExecutionStatusErr {
		t.Errorf("terminal: %v", exec.terminal)
	}
	if len(exec.terminalReasons) != 1 || exec.terminalReasons[0] != domain.EndReasonRejected {
		t.Errorf("end reasons: %v", exec.terminalReasons)
	}
	// Dispatched rows hold a slot.
	if n := held(conc, "r1", "task1"); n != 0 {
		t.Errorf("held=%d want 0", n)
	}
	if !exec.hasEvent(domain.ExecutionEventProtocolError) {
		t.Errorf("missing protocol-error timeline event: %+v", exec.events)
	}
}

func TestHandleDiagnostic_NonFatalEventOnly(t *testing.T) {
	exec := &testExecRepo{
		parent: domain.Execution{ID: "p1", Status: domain.ExecutionStatusRunning},
	}
	w := newWriter(&customFactory{exec: exec, task: &multiTaskRepo{}, trigger: &testTriggerRepo{}}, memstate.NewConcurrencyChecker(nil), memstate.NewWakeIndex())
	if err := w.handleDiagnostic(context.Background(), msg.ExecutionDiagnosticEvent{
		OrgID:       "org1",
		ExecutionID: "p1",
		Code:        "TRANSIENT_ERROR",
		Message:     "hiccup",
		Fatal:       false,
	}); err != nil {
		t.Fatalf("handleDiagnostic: %v", err)
	}
	if len(exec.terminal) != 0 {
		t.Errorf("non-fatal diagnostic must not terminalize: %v", exec.terminal)
	}
	if !exec.hasEvent(domain.ExecutionEventProtocolError) {
		t.Errorf("missing protocol-error timeline event: %+v", exec.events)
	}
}

func TestHandleDiagnostic_StoppingBecomesAbandoned(t *testing.T) {
	exec := &testExecRepo{
		parent: domain.Execution{ID: "p1", TaskID: "task1", RunnerID: "r1", Status: domain.ExecutionStatusStopping},
	}
	w := newWriter(&customFactory{exec: exec, task: &multiTaskRepo{}, trigger: &testTriggerRepo{}}, memstate.NewConcurrencyChecker(nil), memstate.NewWakeIndex())
	if err := w.handleDiagnostic(context.Background(), msg.ExecutionDiagnosticEvent{
		OrgID:       "org1",
		ExecutionID: "p1",
		Code:        "not_found",
		Message:     "no such run",
		Fatal:       true,
	}); err != nil {
		t.Fatalf("handleDiagnostic: %v", err)
	}
	if len(exec.terminal) != 1 || exec.terminal[0] != domain.ExecutionStatusStopped {
		t.Errorf("terminal: %v", exec.terminal)
	}
	if len(exec.terminalReasons) != 1 || exec.terminalReasons[0] != domain.EndReasonAbandoned {
		t.Errorf("end reasons: %v", exec.terminalReasons)
	}
}

func TestHandleDiagnostic_ConnectionScopedNoStateFlip(t *testing.T) {
	exec := &testExecRepo{
		parent: domain.Execution{ID: "p1", Status: domain.ExecutionStatusRunning},
	}
	w := newWriter(&customFactory{exec: exec, task: &multiTaskRepo{}, trigger: &testTriggerRepo{}}, memstate.NewConcurrencyChecker(nil), memstate.NewWakeIndex())
	if err := w.handleDiagnostic(context.Background(), msg.ExecutionDiagnosticEvent{
		OrgID:   "org1",
		Code:    "AUTH_ERROR",
		Message: "token expired",
		Fatal:   true,
	}); err != nil {
		t.Fatalf("handleDiagnostic: %v", err)
	}
	if len(exec.terminal) != 0 || len(exec.events) != 0 {
		t.Errorf("connection-scoped diagnostic must not touch executions: %v %v", exec.terminal, exec.events)
	}
}
