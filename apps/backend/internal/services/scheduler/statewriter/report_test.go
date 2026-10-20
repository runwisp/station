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

