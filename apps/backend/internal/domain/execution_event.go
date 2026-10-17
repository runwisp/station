package domain

import (
	"encoding/json"
	"time"
)

// ExecutionEventKind enumerates the per-execution timeline entries. Each row
// explains one lifecycle transition or diagnostic so the dashboard can always
// say what an execution is (or was) waiting for and why.
type ExecutionEventKind string

const (
	// ExecutionEventEnqueued: the pending row was inserted.
	ExecutionEventEnqueued ExecutionEventKind = "enqueued"
	// ExecutionEventDeferredQueue: dispatch deferred, no free slot.
	ExecutionEventDeferredQueue ExecutionEventKind = "deferred-queue"
	// ExecutionEventDispatched: dispatch cmd published for a runner connection.
	ExecutionEventDispatched ExecutionEventKind = "dispatched"
	// ExecutionEventDaemonAcked: daemon confirmed receipt (the dispatch's ok result).
	ExecutionEventDaemonAcked ExecutionEventKind = "daemon-acked"
	// ExecutionEventRunning: daemon reported the run started.
	ExecutionEventRunning ExecutionEventKind = "running"
	// ExecutionEventProtocolError: daemon refused a command for this
	// execution (detail carries code + message).
	ExecutionEventProtocolError ExecutionEventKind = "protocol-error"
	// ExecutionEventRedispatched: ack deadline lapsed; cmd re-published.
	ExecutionEventRedispatched ExecutionEventKind = "redispatched"
	// ExecutionEventStopRequested: a user asked to stop the execution.
	ExecutionEventStopRequested ExecutionEventKind = "stop-requested"
	// ExecutionEventReaped: abandoned after exhausting dispatch attempts.
	ExecutionEventReaped ExecutionEventKind = "reaped"
	// ExecutionEventTimedOut: expected_terminal_by reaper fired.
	ExecutionEventTimedOut ExecutionEventKind = "timed-out"
	// ExecutionEventSkipped: dropped at decision time (queue/concurrency).
	ExecutionEventSkipped ExecutionEventKind = "skipped"
	// ExecutionEventCorrected: the runner reported how a run ended after it
	// had been marked crashed/connection-lost; detail carries the old and new
	// status.
	ExecutionEventCorrected ExecutionEventKind = "corrected"
	// ExecutionEventResumed: its runner reconnected still running a run
	// marked crashed/connection-lost, so it reads running again; detail
	// carries the new connection.
	ExecutionEventResumed ExecutionEventKind = "resumed"
	// ExecutionEventTerminal: the terminal transition was committed
	// (detail carries status + end reason).
	ExecutionEventTerminal ExecutionEventKind = "terminal"
)

// ExecutionEvent mirrors one `execution_events` row.
type ExecutionEvent struct {
	ID          string
	ExecutionID string
	TS          time.Time
	Kind        ExecutionEventKind
	Detail      string
}

// EventDetail builds the compact-JSON detail string from key/value pairs,
// dropping pairs with empty values. Shared by every timeline writer (and the
// API's read-side synthesized events) so the dashboard can parse details
// uniformly. Returns "" when nothing survives.
func EventDetail(kv ...string) string {
	m := make(map[string]string, len(kv)/2)
	for i := 0; i+1 < len(kv); i += 2 {
		if kv[i+1] != "" {
			m[kv[i]] = kv[i+1]
		}
	}
	if len(m) == 0 {
		return ""
	}
	b, err := json.Marshal(m)
	if err != nil {
		return ""
	}
	return string(b)
}
