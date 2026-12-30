package msg

import (
	"encoding/json"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
)

// ExecutionEnqueueCmd is the API → Scheduler request to enqueue a manual or
// schedule-driven execution. Scheduler creates the row, enforces concurrency,
// and routes the dispatch.
type ExecutionEnqueueCmd struct {
	OrgID string `json:"orgId"`
	// ExecutionID is the row ID minted by the API at dispatch time so the
	// caller can navigate to the execution before the async insert lands. It
	// also keys the scheduler's redelivery dedup (row exists → ack-and-drop).
	// Empty → the scheduler mints one itself (at-least-once semantics).
	ExecutionID    string            `json:"executionId,omitempty"`
	TaskID         string            `json:"taskId"`
	ScheduleID     string            `json:"scheduleId,omitempty"`
	TriggeredBy    string            `json:"triggeredBy"`
	IdempotencyKey string            `json:"idempotencyKey,omitempty"`
	InputValues    map[string]string `json:"inputValues,omitempty"`
	Priority       int               `json:"priority"`
	RequestedAt    time.Time         `json:"requestedAt"`
	// UserID is the user who asked for the run (the creator of the API token
	// it came through); stored as the row's triggered_by_user_id. Empty: none.
	UserID string `json:"userId,omitempty"`
}

// ExecutionDispatchCmd is the Scheduler → Hub dispatch envelope for one
// runner connection; Hub maps it onto the daemon's execution:dispatch.
type ExecutionDispatchCmd struct {
	OrgID        string            `json:"orgId"`
	RunnerID     string            `json:"runnerId"`
	ConnectionID string            `json:"connectionId"`
	ExecutionID  string            `json:"executionId"`
	TaskID       string            `json:"taskId"`
	TaskName     string            `json:"taskName"`
	Priority     int               `json:"priority"`
	TriggeredBy  string            `json:"triggeredBy"`
	InputValues  map[string]string `json:"inputValues"`
	// Params are the run's declared parameters, in declaration order, for a
	// spec other than the daemon's own task. Empty for one of those.
	Params []RunnerTaskParam `json:"params,omitempty"`
	// Attempt is the run's 1-based attempt (retries count up).
	Attempt int             `json:"attempt,omitempty"`
	Script  json.RawMessage `json:"script"`
	Timeout *int            `json:"timeout"` // ms; nil keeps a TOML task's own, 0 is none
	// Per-run execution knobs forwarded to the daemon as the dispatch's
	// options. All optional. GracefulStop is milliseconds (mirrors Timeout);
	// LogMaxSize is bytes; LogOnFull is drop_new/drop_old/kill; Failures is
	// the task's `failures` token list.
	Env map[string]string `json:"env"` // nil = the task's own; empty clears it
	// Secrets are the run's secrets, opened: plaintext values on the
	// in-process bus only, sent to the daemon as options.secrets (it redacts
	// them from the run's output). SecretsUnreadable names the secrets that
	// didn't open (the auth secret changed); the hub refuses such a run
	// rather than start it without them.
	Secrets           map[string]string `json:"secrets,omitempty"`
	SecretsUnreadable []string          `json:"secretsUnreadable,omitempty"`
	GracefulStop      *int              `json:"gracefulStop,omitempty"`
	LogMaxSize        *int64            `json:"logMaxSize,omitempty"`
	LogOnFull         string            `json:"logOnFull,omitempty"`
	// nil = the default policy; empty = no end counts as failed. omitzero,
	// not omitempty: omitempty would drop [] and turn it back into nil.
	Failures []string `json:"failures,omitzero"`
	// LogStorage is where the run's log ends up, resolved at dispatch; it
	// tells the daemon what to upload.
	LogStorage domain.LogStorage `json:"logStorage,omitempty"`
}

// ExecutionStopCmd asks Hub to forward a stop instruction to the daemon.
// Sent only by the scheduler (terminalize.RequestStop), after it won the
// guarded move to `stopping`.
type ExecutionStopCmd struct {
	OrgID       string `json:"orgId"`
	RunnerID    string `json:"runnerId"`
	ExecutionID string `json:"executionId"`
	Reason      string `json:"reason"`
	// ConnectionID (optional) is the connection the execution was dispatched
	// on. Empty: unknown; the hub picks any live connection of the runner.
	ConnectionID string `json:"connectionId,omitempty"`
	// Fingerprint (optional) is the daemon install that ran it. When the
	// named connection is gone, the stop goes to that install's newest
	// connection, and waits while it has none.
	Fingerprint string `json:"fingerprint,omitempty"`
	// Deadline is when the scheduler gives up on the stop (the row's stop
	// deadline). The hub retries a stop the daemon refused as retryable
	// until then; zero means no retries.
	Deadline time.Time `json:"deadline"`
	// Attempt counts the hub's retries of this stop.
	Attempt int `json:"attempt,omitempty"`
}

// ExecutionUpdateEvent is the Hub-published terminal/intermediate state
// transition. Scheduler's statewriter consumes and writes the org DB.
//
// Producers besides Hub: the API's stop path publishes Status="stopping" (the
// stop intent, with the user's reason in EndReason; the statewriter ends a
// pending row or sends the runner the stop) or a terminal stopped/abandoned
// (runner gone), and scheduler-side reconcilers publish the terminal they
// committed so SSE viewers converge. Statewriter's guarded UPDATE makes
// re-consumption of self-published terminals a no-op.
//
// This same struct is the payload of the queued report copy on
// TopicExecutionReport: running, stopping and terminal updates are
// dual-published there so a dropped or late best-effort event never strands
// the row. One struct, two transports: the scheduler-report consumer decodes
// it and runs the identical guarded apply.
type ExecutionUpdateEvent struct {
	OrgID       string     `json:"orgId"`
	ExecutionID string     `json:"executionId"`
	Status      string     `json:"status"`
	ExitCode    *int       `json:"exitCode,omitempty"`
	StartedAt   *time.Time `json:"startedAt,omitempty"`
	FinishedAt  *time.Time `json:"finishedAt,omitempty"`
	EndReason   string     `json:"endReason,omitempty"`
	LogPath     string     `json:"logPath,omitempty"`
	LogSize     int64      `json:"logSize,omitempty"`
	// LogChunks is how many chunks a streamed run uploaded (nil: unknown),
	// so they can be dropped once the archive landed.
	LogChunks *int `json:"logChunks,omitempty"`
	domain.TerminalReport
	// RunnerID is the runner whose connection sent the frame (set by Hub on
	// updates and acks). The statewriter ignores a frame for an execution of
	// another runner. Empty (any other producer): unchecked.
	RunnerID string `json:"runnerId,omitempty"`
	// DaemonAck marks the daemon's acceptance of the dispatch (its ok result,
	// or an accepted update): no status change. Status is empty on ack events.
	DaemonAck bool `json:"daemonAck,omitempty"`
	// ConnectionID and Seq name the daemon update a queued report came from
	// (Hub sets them); the report consumer echoes them in
	// ExecutionReportDone. Empty on every other producer's reports.
	ConnectionID string `json:"connectionId,omitempty"`
	Seq          int64  `json:"seq,omitempty"`
	// Service is set on a service instance's run, which the daemon started
	// itself: no row exists until the statewriter records it from this.
	Service *ServiceRun `json:"service,omitempty"`
	// Reconciled marks events synthesized by a scheduler-side reconciler
	// (ack-timeout, disconnect, stop-reconcile, reaper) rather than received
	// from a daemon.
	Reconciled bool `json:"reconciled,omitempty"`
}

// ExecutionReportDone says the queued report of a daemon's update is done
// with: applied, or Failed after its last delivery attempt.
type ExecutionReportDone struct {
	OrgID        string `json:"orgId"`
	ConnectionID string `json:"connectionId"`
	Seq          int64  `json:"seq"`
	Failed       bool   `json:"failed,omitempty"`
	// RunnerID and ExecutionID are set when the report ended a run whose CPU and
	// memory history is worth keeping: it failed, and was measured for long enough.
	RunnerID    string `json:"runnerId,omitempty"`
	ExecutionID string `json:"executionId,omitempty"`
}

// ExecutionDiagnosticEvent is published by Hub when a daemon refuses a
// dispatch or a stop (an error result). Fatal diagnostics (not retryable)
// terminalize the execution (err/rejected); the rest are recorded on its
// timeline.
type ExecutionDiagnosticEvent struct {
	OrgID        string    `json:"orgId"`
	ExecutionID  string    `json:"executionId,omitempty"`
	RunnerID     string    `json:"runnerId"`
	ConnectionID string    `json:"connectionId"`
	Code         string    `json:"code"`
	Message      string    `json:"message"`
	Fatal        bool      `json:"fatal"`
	At           time.Time `json:"at"`
}

// ServiceRun names the service instance a daemon-started run belongs to.
// ConnectionID and Fingerprint name the reporting daemon, recorded on the row
// like a dispatch's so stops and log tails reach it and a reconnect adopts
// the run.
type ServiceRun struct {
	Service      domain.ServiceRef `json:"service"`
	Instance     int               `json:"instance"`
	ConnectionID string            `json:"connectionId"`
	Fingerprint  string            `json:"fingerprint,omitempty"`
}
