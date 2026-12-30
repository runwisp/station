package domain

import (
	"encoding/json"
	"time"
)

// ExecutionStatus is the 10-state execution lifecycle:
// pending → dispatched → running → terminal, with `stopping` as the
// in-between for user stops. `dispatched` means the scheduler published the
// dispatch cmd but the daemon hasn't confirmed (the dispatch's ok result) or started
// (execution:update running) yet.
type ExecutionStatus string

const (
	ExecutionStatusPending    ExecutionStatus = "pending"
	ExecutionStatusDispatched ExecutionStatus = "dispatched"
	ExecutionStatusRunning    ExecutionStatus = "running"
	ExecutionStatusOK         ExecutionStatus = "ok"
	ExecutionStatusErr        ExecutionStatus = "err"
	ExecutionStatusStopping   ExecutionStatus = "stopping"
	ExecutionStatusStopped    ExecutionStatus = "stopped"
	ExecutionStatusSkip       ExecutionStatus = "skip"
	ExecutionStatusTimeout    ExecutionStatus = "timeout"
	ExecutionStatusCrashed    ExecutionStatus = "crashed"
)

// ValidExecutionID reports whether id is safe to accept as an execution ID
// from a daemon, which names its own service runs: 1 to 64 characters of
// [0-9A-Za-z_-]. Station and daemon both mint ULIDs; the check only keeps an
// ID safe as an object-key segment (no "/" or "..") and bounded as a map key.
func ValidExecutionID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, c := range []byte(id) {
		ok := c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c == '_' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}

// Failed reports whether a run ended in failure: an error, a timeout or a
// crash. A stopped or skipped run is not a failure.
func (s ExecutionStatus) Failed() bool {
	return s == ExecutionStatusErr || s == ExecutionStatusTimeout || s == ExecutionStatusCrashed
}

// IsTerminal returns true for end-of-life states: anything statewriter has
// already committed and the row will not transition again.
func (s ExecutionStatus) IsTerminal() bool {
	switch s {
	case ExecutionStatusOK,
		ExecutionStatusErr,
		ExecutionStatusTimeout,
		ExecutionStatusCrashed,
		ExecutionStatusStopped,
		ExecutionStatusSkip:
		return true
	default:
		return false
	}
}

// EndedOnDisconnect reports whether the station ended this run
// crashed/connection-lost because its runner stayed away past the disconnect
// grace. That is a guess: the runner may still be running it, so a stop still
// applies and the runner's own report corrects it.
func (e Execution) EndedOnDisconnect() bool {
	return e.Status == ExecutionStatusCrashed && e.EndReason != nil && *e.EndReason == EndReasonConnectionLost
}

// IsActive is the complement of IsTerminal for known statuses: the row can
// still transition (pending, dispatched, running, stopping).
func (s ExecutionStatus) IsActive() bool {
	switch s {
	case ExecutionStatusPending,
		ExecutionStatusDispatched,
		ExecutionStatusRunning,
		ExecutionStatusStopping:
		return true
	default:
		return false
	}
}

// HoldsConcurrencySlot reports whether an execution in this status has a
// claimed concurrency slot that must be released on terminalization. The
// slot is claimed at dispatch time, so pending rows never hold one.
func (s ExecutionStatus) HoldsConcurrencySlot() bool {
	switch s {
	case ExecutionStatusDispatched,
		ExecutionStatusRunning,
		ExecutionStatusStopping:
		return true
	default:
		return false
	}
}

// EndReason explains why a non-OK execution terminated.
type EndReason string

const (
	EndReasonQueueLimit       EndReason = "queue-limit"
	EndReasonConcurrencyLimit EndReason = "concurrency-limit"
	EndReasonConnectionLost   EndReason = "connection-lost"
	EndReasonManualStop       EndReason = "manual-stop"
	EndReasonTimeout          EndReason = "timeout"
	EndReasonAbandoned        EndReason = "abandoned"
	// EndReasonDispatchTimeout means the runner never acknowledged the
	// dispatch within the ack deadline (after bounded re-dispatch attempts).
	EndReasonDispatchTimeout EndReason = "dispatch-timeout"
	// EndReasonRejected means the daemon refused the execution with a fatal
	// protocol error (validation/conflict). The detail rides the timeline.
	EndReasonRejected EndReason = "rejected"
	// EndReasonSuperseded marks a pending retry child cancelled because its
	// crashed parent turned out to still be running on the daemon (a network
	// blip, not a real crash). The parent's eventual terminal report stands;
	// skipping the child prevents a concurrent double execution. Terminal
	// status is `skip`.
	EndReasonSuperseded EndReason = "superseded"
	// EndReasonTaskDisabled marks a queued run skipped because its task was
	// dropped from its runner's config, or (a cron or trigger-chain run) was
	// disabled, before the run started.
	// Terminal status is `skip`.
	EndReasonTaskDisabled EndReason = "task-disabled"
	// EndReasonStartFailed marks a run whose process never started (the
	// daemon's start_failed). Terminal status is `err`.
	EndReasonStartFailed EndReason = "start-failed"
	// The daemon's own end reasons that say more than the status does, kept
	// so the dashboard can explain the run (forwarder.reasonEndReason).
	// EndReasonCrashed: the process died abnormally (status err).
	EndReasonCrashed EndReason = "crashed"
	// EndReasonLogOverflow: killed because its output passed logMaxSize
	// with logOnFull = kill (status err).
	EndReasonLogOverflow EndReason = "log-overflow"
	// EndReasonUnhealthy: a service instance its health check stopped
	// (status err).
	EndReasonUnhealthy EndReason = "unhealthy"
	// EndReasonContainerDown: a compose_service run whose container was not
	// running (status err).
	EndReasonContainerDown EndReason = "container_down"
	// EndReasonAgentFailed: the run's AI agent couldn't do its work (status
	// err).
	EndReasonAgentFailed EndReason = "agent-failed"
	// EndReasonNeedsInput: the run's AI agent asked for permission and nobody
	// answered in time (status err). Never retried: it would only ask again.
	EndReasonNeedsInput EndReason = "needs-input"
	// EndReasonOutOfMemory: killed for using more than its max_memory
	// (status err).
	EndReasonOutOfMemory EndReason = "out-of-memory"
	// EndReasonDaemonStopped: still running when the daemon shut down
	// (status stopped).
	EndReasonDaemonStopped EndReason = "daemon-stopped"
	// EndReasonMissed: a cron tick that never ran because the daemon was
	// down at its time, recorded at restart (status skip).
	EndReasonMissed EndReason = "missed"
	// EndReasonDSTSkipped: the repeated wall-clock tick of a DST fall-back
	// (status skip).
	EndReasonDSTSkipped EndReason = "dst-skipped"
)

// TriggerType is the human-readable form ("manual", "schedule", "success",
// "failure", "service"). The DB stores the 1-char TriggerCode; conversions
// live below.
type TriggerType string

const (
	TriggerManual   TriggerType = "manual"
	TriggerSchedule TriggerType = "schedule"
	TriggerSuccess  TriggerType = "success"
	TriggerFailure  TriggerType = "failure"
	// TriggerService is a service instance's run: its daemon started it.
	TriggerService TriggerType = "service"
)

// TriggerCode is the 1-char DB encoding of TriggerType.
type TriggerCode string

const (
	TriggerCodeManual   TriggerCode = "m"
	TriggerCodeSchedule TriggerCode = "s"
	TriggerCodeSuccess  TriggerCode = "x"
	TriggerCodeFailure  TriggerCode = "f"
	TriggerCodeService  TriggerCode = "v"
)

// Encode converts the human form to the on-disk code. Unknown values default
// to manual.
func (t TriggerType) Encode() TriggerCode {
	switch t {
	case TriggerSchedule:
		return TriggerCodeSchedule
	case TriggerSuccess:
		return TriggerCodeSuccess
	case TriggerFailure:
		return TriggerCodeFailure
	case TriggerService:
		return TriggerCodeService
	default:
		return TriggerCodeManual
	}
}

// Decode converts the on-disk code back to the human form. Unknown codes
// default to manual.
func (c TriggerCode) Decode() TriggerType {
	switch c {
	case TriggerCodeSchedule:
		return TriggerSchedule
	case TriggerCodeSuccess:
		return TriggerSuccess
	case TriggerCodeFailure:
		return TriggerFailure
	case TriggerCodeService:
		return TriggerService
	default:
		return TriggerManual
	}
}

// Execution mirrors the per-org `executions` row (org/001 + 003 columns).
// Nullable fields are pointers so the zero value cleanly represents "unset".
type Execution struct {
	ID     string
	TaskID string
	// TaskName is the task's name, set by the run list reads only.
	TaskName string
	// TaskDisplayName is the task's Task.DisplayName, set by the run list
	// reads only.
	TaskDisplayName             string
	ScheduleID                  *string
	RunnerID                    string
	RunnerConnectionID          *string
	RunnerConnectionFingerprint *string
	Status                      ExecutionStatus
	StartedAt                   *time.Time
	FinishedAt                  *time.Time
	ExitCode                    *int
	EndReason                   *EndReason
	LogPath                     *string
	LogSize                     *int64
	TerminalReport
	Script             json.RawMessage
	InputValues        map[string]string
	RetryOfExecutionID *string
	RetryAttempt       int
	DispatchAfter      *time.Time
	DispatchAttempts   int
	ExpectedTerminalBy *time.Time
	DaemonAckedAt      *time.Time
	AckDeadline        *time.Time
	AckAttempts        int
	// QueuedAt is when the row was first deferred waiting for a concurrency
	// slot (concurrencyBehavior=queue); nil if it never waited.
	QueuedAt *time.Time
	// AlertAt is when the active run is next worth an alert: run.late until it
	// runs, run.long_running after. Nil: nothing to alert about, or already
	// alerted.
	AlertAt                *time.Time
	TaskCounter            int64
	Priority               int
	TriggeredBy            TriggerCode
	TriggeredByExecutionID *string
	// ServiceInstance is a service run's 0-based instance slot; nil for
	// every other run.
	ServiceInstance *int
	// TriggeredByUserID is the user who ran it by hand (a manual run or
	// rerun, directly or through their API token); nil for runs the scheduler
	// started.
	TriggeredByUserID *string
	// StoppedByUserID is the user who asked to stop it; nil otherwise.
	StoppedByUserID *string
	IdempotencyKey  *string
	CreatedAt       time.Time
	UpdatedAt       time.Time
	// DeletedAt is the soft-delete tombstone: non-nil means the execution is
	// hidden from the history/overview lists (restorable until the retention
	// cascade hard-deletes it). Only terminal executions are ever soft-deleted.
	DeletedAt *time.Time
}

// LateStartAfter is how long after it was due a run that hasn't started raises
// run.late. Past the first offline retries and the usual wait for a slot, well
// inside an hourly task's gap.
const LateStartAfter = 15 * time.Minute

// TerminalReport is what a daemon reports about a finished run beyond its
// status. Every field is nil when unknown: older daemons, Station-side
// reconcilers (timeout, disconnect, ...), and runs never spawned or too short
// to sample.
type TerminalReport struct {
	// IsFailure is the task's `failures` verdict, and decides a daemon-reported
	// run's ok or err: a non-zero exit the policy excludes is ok with
	// IsFailure false (rows from before that was so stay err).
	IsFailure *bool `json:"isFailure,omitempty"`
	// PeakMemoryBytes is the highest resident memory of the run's process group.
	PeakMemoryBytes *int64 `json:"peakMemoryBytes,omitempty"`
	// CPUTimeMs is user + system CPU time of the run's processes.
	CPUTimeMs *int64 `json:"cpuTimeMs,omitempty"`
	// MemoryKiBSeconds is the memory it held times how long, in KiB x seconds.
	MemoryKiBSeconds *int64 `json:"memoryKibSeconds,omitempty"`
	// Signal names the signal that killed the run's process (SIGKILL, or
	// SIG<number> when unnamed); ExitCode is then nil. Empty = none.
	Signal string `json:"signal,omitempty"`
	// LogFirstLine is the absolute line the stored archive starts at: the
	// runner rotated the lines before it away (logOnFull drop_old). It rides
	// with the report so it lands with the archive on every path that
	// attaches one.
	LogFirstLine int64 `json:"logFirstLine,omitempty"`
}

// ExecutionListFilter carries the optional filters, dynamic sort, and
// pagination shared by the task- and runner-scoped execution list/count
// queries. The zero value is "no filters, newest-first": an empty Status,
// Trigger, or date bound skips that predicate, a nil ExitCode skips the
// exit-code predicate, and an empty Sort is the creation order, newest first.
type ExecutionListFilter struct {
	// RunnerID / TaskID narrow by equality; "" = no filter. The runner- and
	// task-scoped repo reads overwrite their own scope field, so callers set
	// these only for the org-wide list.
	RunnerID string
	TaskID   string
	// TaskIDs narrows to the runs of any of these tasks (one task's copies on
	// its runners); empty = no filter.
	TaskIDs []string
	// Scope narrows to a caller's scoped task grants; nil = no filter.
	Scope       *TaskScope
	Status      string      // executions.status equality; "" = no filter
	Trigger     TriggerCode // executions.triggered_by equality (1-char code); "" = no filter
	ExitCode    *int        // executions.exit_code equality; nil = no filter
	FromMS      int64       // started_at >= FromMS (unix ms); 0 = no filter
	ToMS        int64       // started_at <= ToMS (unix ms); 0 = no filter
	Sort        string      // RunSortCreated or RunSortDuration; "" = RunSortCreated
	Asc         bool        // oldest (or shortest) first; the zero value is newest first
	DeletedOnly bool        // false = live (non-deleted) rows; true = trash view (soft-deleted only)
	After       *RunListKey // nil = the first page
	Limit       int
}

// Run list orders. Created is the id order (ULIDs, so creation time);
// duration is finished_at - started_at, with an unfinished run (no duration
// yet) sorting as -1, the shortest. Both end on the id.
const (
	RunSortCreated  = "created"
	RunSortDuration = "duration"
)

// RunListKey is a run's place in the list order, the keyset a page resumes
// after. DurationMs is read only under RunSortDuration.
type RunListKey struct {
	DurationMs int64
	ID         string
}

// ListKey returns e's place in the run list order.
func (e Execution) ListKey() RunListKey {
	d := int64(-1)
	if e.StartedAt != nil && e.FinishedAt != nil {
		d = e.FinishedAt.Sub(*e.StartedAt).Milliseconds()
	}
	return RunListKey{DurationMs: d, ID: e.ID}
}

// TaskLatestRun is the newest execution of a single task, projected down to
// just what the tasks list needs to show a per-task "latest run" (status, when,
// duration). Populated per task by the tasks-list read path and folded into the
// task DTO, mirroring the nextRunAt enrichment.
type TaskLatestRun struct {
	ExecutionID string
	Status      ExecutionStatus
	CreatedAt   time.Time
	StartedAt   *time.Time
	FinishedAt  *time.Time
}

// RunTask names the task and runner a run belongs to, as org-wide log search
// checks and labels each hit. TaskName is the task's display name.
type RunTask struct {
	TaskID   string
	TaskName string
	RunnerID string
	// TaskCounter is the run's number within its task; 0 when it has none.
	TaskCounter int64
	StartedAt   *time.Time
}

// ExecutionSummaryFilter narrows the run-health rollup to some tasks (one
// task's copies on several runners, say), one runner and the caller's scope (each optional), its outcome counts to runs
// enqueued within Window. Bounding the window keeps the read independent of
// kept history. NoServices leaves service runs out: they last for days and
// end on a stop, which says little about how the runner is doing.
type ExecutionSummaryFilter struct {
	TaskIDs    []string
	RunnerID   string
	Scope      *TaskScope
	NoServices bool
	Window     time.Duration
}

// ExecutionSummary is a run-health rollup over non-deleted executions.
// Total, Succeeded ('ok'), Failed ('err'/'timeout'/'crashed'), the last
// times and the durations cover only executions enqueued within the filter's
// window. Active (dispatched/running/stopping) and Pending count every such
// row regardless of age: a week-old queued run is still queued. Total also
// includes the neither-success-nor-failure terminal states ('stopped'/'skip'),
// so the buckets need not sum to Total.
type ExecutionSummary struct {
	Total     int64
	Succeeded int64
	Failed    int64
	Active    int64
	Pending   int64
	// LastFailureAt and LastSuccessAt are the finished_at of the most recent
	// failed and successful run, or nil when there are none.
	LastFailureAt *time.Time
	LastSuccessAt *time.Time
	// AvgSuccessDurationMs and MedianSuccessDurationMs are the mean and the
	// median wall-clock duration of successful runs, or nil when there are none.
	AvgSuccessDurationMs    *int64
	MedianSuccessDurationMs *int64
	// Hours is ExecutionSummaryHours consecutive UTC hours, oldest first, the
	// last one the current (partial) hour. Empty hours carry zero counts.
	Hours []ExecutionHour
}

// ExecutionSummaryHours is how many hourly buckets ExecutionSummary.Hours holds.
const ExecutionSummaryHours = 24

// ExecutionHour is one hour of the summary's breakdown: runs that started (or,
// not started yet, were enqueued) in [Start, Start+1h). Succeeded and Failed
// use the summary's buckets; Other is everything else (stopped, skip, pending,
// in-flight).
type ExecutionHour struct {
	Start     time.Time
	Succeeded int64
	Failed    int64
	Other     int64
}

// Automatic reports whether a scheduler path started the run on its own: a
// cron fire or a trigger chain, not a manual run and not a retry.
func (e Execution) Automatic() bool {
	return e.TriggeredBy.Decode() != TriggerManual && e.RetryAttempt == 0
}

// QueueCounts is one moment's view of what a task's queue cap depends on.
type QueueCounts struct {
	// Waiting is the task's pending runs, retries left out.
	Waiting int
	// TaskActive and RunnerActive are the runs holding a concurrency slot of
	// the task and of its runner.
	TaskActive, RunnerActive int
	// RunnerLimit is the runner's concurrency limit, 0 for none.
	RunnerLimit int
}
