package domain

import (
	"encoding/json"
	"slices"
	"time"
)

// Distribution controls how a task fans out across runner connections.
type Distribution string

const (
	DistributionLoadBalanced Distribution = "load-balanced"
	DistributionFanOut       Distribution = "fan-out"
)

// ConcurrencyBehavior is what a task does when a concurrency cap (its own or
// its runner's) is hit: queue, skip, or terminate (see dispatch.Decide).
type ConcurrencyBehavior string

const (
	ConcurrencyBehaviorQueue     ConcurrencyBehavior = "queue"
	ConcurrencyBehaviorSkip      ConcurrencyBehavior = "skip"
	ConcurrencyBehaviorTerminate ConcurrencyBehavior = "terminate"
)

// Valid reports whether b is a known concurrency behavior. It is the single
// source of the valid set; both the task and runner validators wrap it with
// their own sentinel error.
func (b ConcurrencyBehavior) Valid() bool {
	switch b {
	case ConcurrencyBehaviorQueue, ConcurrencyBehaviorSkip, ConcurrencyBehaviorTerminate:
		return true
	default:
		return false
	}
}

// RestartPolicy controls auto-restart on crash.
type RestartPolicy string

const (
	RestartNever     RestartPolicy = "never"
	RestartAlways    RestartPolicy = "always"
	RestartOnFailure RestartPolicy = "on-failure"
)

// RetryBackoff is the curve used to space retries.
type RetryBackoff string

const (
	RetryBackoffLinear      RetryBackoff = "linear"
	RetryBackoffExponential RetryBackoff = "exponential"
)

// TaskKind distinguishes a scheduled/manual run-to-completion task from an
// always-on service the daemon supervises. Station never schedules a service: it
// declares it via the service:apply protocol message.
//
// The kind is always explicit ("task" or "service"): the REST API requires it,
// the daemon emits it verbatim on every sync row, and it is stored verbatim.
// There is no empty/default spelling to normalize on either side.
type TaskKind string

const (
	KindTask    TaskKind = "task"
	KindService TaskKind = "service"
)

// IsService reports whether the task is an always-on service.
func (k TaskKind) IsService() bool { return k == KindService }

// CanStartRuns reports whether a run of the task may start at all. A task
// its runner's config no longer lists (trashed) never runs, whatever would
// start it: cron, a manual or bulk run, a retry, a trigger chain, or a run
// queued before. Neither does a service: its daemon supervises it and starts
// its runs. A disabled task still runs when asked to (RunsAutomatically).
func (t Task) CanStartRuns() bool { return !t.Trashed() && !t.Kind.IsService() }

// IsConfigScript reports whether script is a reference to a task in the
// runner's own runwisp.toml (spec type "config"), rather than a script the
// station holds.
func IsConfigScript(script json.RawMessage) bool { return ScriptType(script) == "config" }

// ScriptType is a script's spec type ("container", "shell", "config", ...);
// "" when it names none.
func ScriptType(script json.RawMessage) string {
	var head struct {
		Type string `json:"type"`
	}
	_ = json.Unmarshal(script, &head)
	return head.Type
}

// BuildsContainer reports whether a run of the task builds a container image
// before it starts; a task synced from runwisp.toml says so in its resolved
// script.
func (t Task) BuildsContainer() bool {
	script := t.Script
	if len(t.ResolvedScript) > 0 {
		script = t.ResolvedScript
	}
	return ScriptType(script) == "container"
}

// RunsAutomatically reports whether cron and trigger chains start the task.
// Disabling a task stops only those: a manual or bulk run, and a retry of any
// run, still start.
func (t Task) RunsAutomatically() bool { return t.Enabled && t.CanStartRuns() }

// MayStart reports whether exec, a queued run of the task, may start now: a
// cron or trigger-chain run of a task disabled since it was queued is
// dropped, a manual run or a retry is not.
func (t Task) MayStart(exec Execution) bool {
	if !t.CanStartRuns() {
		return false
	}
	return t.Enabled || !exec.Automatic()
}

// Valid reports whether k is a known kind.
func (k TaskKind) Valid() bool {
	return k == KindTask || k == KindService
}

// ServiceRestartBackoff is the curve used to space a service instance's
// supervisor restarts (distinct from RetryBackoff, which spaces
// run-to-completion retries). Mirrors the daemon's restart_backoff enum.
type ServiceRestartBackoff string

const (
	ServiceRestartConstant    ServiceRestartBackoff = "constant"
	ServiceRestartLinear      ServiceRestartBackoff = "linear"
	ServiceRestartExponential ServiceRestartBackoff = "exponential"
)

// Valid reports whether b is a known service restart backoff curve. The empty
// string is NOT valid here (callers treat unset as the daemon default before
// validating).
func (b ServiceRestartBackoff) Valid() bool {
	switch b {
	case ServiceRestartConstant, ServiceRestartLinear, ServiceRestartExponential:
		return true
	default:
		return false
	}
}

// ServiceDesiredState is the persisted record of whether an operator wants a
// service running or stopped: distinct from the live supervisor state the
// daemon reports back. It drives the autostart flag on reconcile-on-connect so
// a manual stop survives a daemon restart and a running service comes up on
// every connecting runner. Empty for non-service tasks.
type ServiceDesiredState string

const (
	ServiceDesiredRunning ServiceDesiredState = "running"
	ServiceDesiredStopped ServiceDesiredState = "stopped"
)

// MissedRunPolicy chooses what the scheduler does with cron ticks missed while
// the scheduler (or a needed runner) was down: distinct from the per-execution
// offline-backoff. Mirrors the daemon's model.MissedRunPolicy: latest fires one
// catch-up run for the backlog, all fires one per missed tick (capped by
// MaxCatchUpRuns, dropping the oldest), skip drops the backlog entirely.
type MissedRunPolicy string

const (
	MissedRunLatest MissedRunPolicy = "latest"
	MissedRunAll    MissedRunPolicy = "all"
	MissedRunSkip   MissedRunPolicy = "skip"
)

// Valid reports whether p is a known policy. The empty string is NOT valid
// here (callers treat unset as the latest default before validating); it is
// the single source of the valid set for the task validator.
func (p MissedRunPolicy) Valid() bool {
	switch p {
	case MissedRunLatest, MissedRunAll, MissedRunSkip:
		return true
	default:
		return false
	}
}

// ServiceState is the rollup health of a supervised service as last reported by
// the daemon over service:status: running, degraded, stopped, or fatal. Station
// stores the reported string verbatim (it never computes it) and treats an
// unrecognized value as opaque, so a newer daemon's state never collapses onto
// a wrong enum the way a typed decode would. Mirrors the daemon's service-state
// rollup.
type ServiceState string

const (
	ServiceStateRunning  ServiceState = "running"
	ServiceStateDegraded ServiceState = "degraded"
	ServiceStateStopped  ServiceState = "stopped"
	ServiceStateFatal    ServiceState = "fatal"
	// ServiceStateRemoved is a daemon's last word on a service it no longer
	// has: the station forgets that daemon's snapshot instead of storing it.
	ServiceStateRemoved ServiceState = "removed"
)

// ServiceInstanceState is one supervised instance's lifecycle state: running,
// restarting, stopped, or fatal. Stored verbatim like ServiceState.
type ServiceInstanceState string

// ServiceInstanceStatus is one instance's latest reported supervisor state.
// LastExitCode is nil when the instance has not exited yet, or was killed by
// a signal: then LastSignal names it (SIGKILL).
type ServiceInstanceStatus struct {
	Index        int
	State        ServiceInstanceState
	PID          int
	StartedAt    *time.Time
	RestartCount int
	// StartFails counts failed starts in a row since the instance last ran
	// healthy (operator stops and restarts don't count): the crash signal.
	// nil from daemons too old to report it.
	StartFails   *int
	LastExitCode *int
	LastSignal   string
	// ExecutionID is the instance's current or latest run; "" before its
	// first.
	ExecutionID string
	// Daemon labels the daemon running the instance when more than one daemon
	// reports the service (one runner token on several hosts); "" otherwise.
	// It is the daemon's hostname (its fingerprint before its first system
	// snapshot), with " (" + the fingerprint's last 6 characters + ")" added
	// when two of the runner's daemons would read the same.
	Daemon string
}

// ServiceReporter identifies the daemon a service:status came from: Key is
// its fingerprint (else its connection id), ConnectionID the connection it
// reported over, whose system snapshot names the daemon's host for the
// dashboard.
type ServiceReporter struct {
	Key          string
	ConnectionID string
}

// ServiceDaemonState is one daemon's latest state of a service.
type ServiceDaemonState struct {
	Daemon string // ServiceReporter.Key
	State  ServiceState
}

// ServiceStatus is the latest supervisor snapshot of a service, reported by the
// daemon over service:status and kept only in the live registry (latest-
// snapshot-only, no DB write: mirrors SystemStats and the no-per-heartbeat-
// write cost rule). It
// has no identity of its own; it is always read in the context of a known
// ServiceRef names a service the way its runner's daemon knows it: exactly
// one of TaskID (a service the station declared, by its task ID) and
// TaskName (one from the daemon's runwisp.toml, by name).
type ServiceRef struct {
	TaskID   string `json:"taskId,omitempty"`
	TaskName string `json:"taskName,omitempty"`
}

// ServiceRef is how t's daemon knows it: a TOML-synced service by name, a
// station-declared one by its ID.
func (t Task) ServiceRef() ServiceRef {
	if t.Sync != nil {
		return ServiceRef{TaskName: t.Name}
	}
	return ServiceRef{TaskID: t.ID}
}

// Valid reports whether exactly one of the two is set.
func (r ServiceRef) Valid() bool { return (r.TaskID == "") != (r.TaskName == "") }

// Key is r as one string for in-memory maps, where a name can never pass for
// an ID. It is never parsed back.
func (r ServiceRef) Key() string {
	if r.TaskID != "" {
		return "id:" + r.TaskID
	}
	return "name:" + r.TaskName
}

// (runner, service task). TaskID is the service's ServiceRef.Key until the
// API layer restamps the station task ID. ReportedAt is stamped station-side
// on write so a reader can judge freshness independent of the daemon clock.
type ServiceStatus struct {
	TaskID           string
	State            ServiceState
	DesiredInstances int
	RunningInstances int
	Instances        []ServiceInstanceStatus
	ReportedAt       time.Time
	// Daemons holds each reporting daemon's own state; State, the instance
	// counts and Instances combine them.
	Daemons []ServiceDaemonState
}

// TaskTriggerCondition selects when a target task is fired by a source task.
type TaskTriggerCondition string

const (
	TaskTriggerOnSuccess TaskTriggerCondition = "success"
	TaskTriggerOnFailure TaskTriggerCondition = "failure"
	TaskTriggerAlways    TaskTriggerCondition = "always"
)

// TaskTrigger mirrors the per-org `task_triggers` row. A trigger fires the
// target task whenever the source task transitions into the matching state.
type TaskTrigger struct {
	SourceTaskID string
	TargetTaskID string
	Condition    TaskTriggerCondition
}

// Task mirrors the per-org `tasks` row.
type Task struct {
	ID       string
	RunnerID string
	Name     string
	// Group and Description are task-organisation metadata mirroring the
	// daemon's model.Task fields. Description arrives on runner sync; both are
	// editable for station-authored tasks. Empty string means unset.
	Group       string
	Description string
	// ComposeService is the compose service a runner's runwisp.toml imported
	// the task from ([compose.<alias>]); empty for any other task. Runner sync
	// sets it, nothing else writes it.
	ComposeService string
	// DisplayName is the name users see: ComposeService unless that is
	// ambiguous on the runner, else Name (see the task_display_name SQL
	// function). Set by the reads that select it; writes ignore it.
	DisplayName         string
	Distribution        Distribution
	ConcurrencyLimit    *int
	ConcurrencyBehavior ConcurrencyBehavior
	MaxQueueSize        *int
	RestartPolicy       RestartPolicy
	RetryDelay          *int
	RetryBackoff        *RetryBackoff
	MaxRetries          *int
	Timeout             *int
	// WarnAfter raises one run.long_running for a run still going this many
	// milliseconds after it started, without stopping it. Nil/0 = never. The
	// scheduler arms it when a run starts (Execution.AlertAt); it is not part
	// of the dispatch. Mirrors the daemon's warn_after.
	WarnAfter *int
	// Per-run execution knobs carried through dispatch as
	// ExecutionPayload.taskConfig and honored by the daemon on the dynamically
	// built station task. Env is overlaid on the run's process env (the only way
	// a station shell run sets env); GracefulStop is the SIGTERM→SIGKILL window
	// in milliseconds (mirrors Timeout); LogMaxSize caps per-run log bytes;
	// LogOnFull (drop_new/drop_old/kill) is the overflow policy. Nil/empty
	// means "use the daemon default".
	Env map[string]string
	// Secrets are the task's write-only variables, set in Station: name to
	// sealed value (secretbox wire form), never opened outside a dispatch.
	// They reach the run's env like Env (disjoint from it) and the daemon
	// redacts their values from the run's output. On a runwisp.toml task they
	// ride the env override (see DaemonKnobs).
	Secrets map[string]string
	// TOMLSecretNames are the names of the runwisp.toml secrets the runner's
	// sync reported for the task; their values stay on the runner.
	TOMLSecretNames []string
	GracefulStop    *int
	LogMaxSize      *int64
	LogOnFull       string
	// LogStorage is where this task's execution logs go; "" inherits the
	// org setting (see LogStorage).
	LogStorage LogStorage
	// Failures is the task's `failures` classification (runwisp.toml grammar:
	// reason names, exit codes/ranges, output:<regex>, bare or +/- deltas),
	// carried in the dispatch taskConfig. Station-created tasks only: a
	// runner-synced task is classified by its runwisp.toml. Nil = the
	// daemon's built-in default; deltas adjust that built-in default too; a
	// non-nil empty list means no end counts as failed (runwisp.toml
	// `failures = []`), so keep the two apart when copying or encoding. A
	// runner's [defaults] never reaches a Station task (no other knob inherits it
	// either), so one task classifies runs the same on every runner.
	Failures []string
	// Missed-cron-tick policy (station owns scheduling). CatchUp empty means the
	// daemon default (latest); MaxCatchUpRuns nil means the default 100, and
	// only applies when CatchUp == all. See MissedRunPolicy.
	CatchUp        MissedRunPolicy
	MaxCatchUpRuns *int
	// Jitter caps how far a scheduled fire may slip, in milliseconds. The
	// scheduler adds a bounded random offset in [0, Jitter] to each computed
	// next_run_at so cron tasks sharing a fire time spread out instead of
	// stampeding. Nil/0 means no jitter. Station-side scheduling only (never in
	// the dispatch payload); manual "run now" is never jittered. Mirrors the
	// daemon's model.Task.Jitter (which is nanoseconds; station is milliseconds
	// like every other duration knob).
	Jitter *int
	// Always-on service fields. Kind=="service" makes this a
	// supervised service the daemon keeps Instances copies of alive; station
	// declares it via service:apply rather than scheduling it. Autostart brings
	// it up the moment it is applied. RestartDelay is the base backoff before
	// each instance restart in milliseconds; RestartBackoff is the curve;
	// BackoffResetAfter is the healthy-run threshold in milliseconds after which
	// an instance's restart counter resets. Nil/empty means "use the daemon
	// default". These mirror the daemon's model.Task service fields.
	Kind              TaskKind
	Instances         *int
	Autostart         bool
	RestartDelay      *int
	RestartBackoff    *ServiceRestartBackoff
	BackoffResetAfter *int
	// DesiredState is the Station's persisted desired running/stopped record for a
	// service, seeded from Autostart on create and flipped by ControlService.
	// Empty for non-service tasks. Drives autostart on reconcile-on-connect.
	DesiredState ServiceDesiredState
	// OverriddenFields is the set of canonical field keys an operator has edited
	// on this runner-synced task (e.g. "instances", "script", "env"). For each
	// key present, buildSyncedTask keeps the station value across re-sync instead
	// of overlaying the daemon's TOML snapshot: the station stays sticky per-field
	// until the key is cleared via the clear-override endpoint. Nil/empty means
	// fully TOML-tracked. The running/stopped dimension is owned separately by
	// DesiredState (implicitly always-sticky) and never appears here.
	OverriddenFields []string
	Priority         int
	Script           json.RawMessage
	// ResolvedScript is the daemon's fully-resolved execution def, stored on
	// every sync. It is server-derived and read-only: the canonical Script
	// for a synced task is a config reference; ResolvedScript powers the
	// dashboard's resolved-execution preview + "Convert to Editable Task".
	ResolvedScript json.RawMessage
	// Sync is the marker of the runner sync that last wrote this task; non-nil
	// means the task comes from the runner's runwisp.toml, nil that it was
	// authored in Station.
	Sync    *string
	Enabled bool
	// NoManualTrigger is set for a runner task whose runwisp.toml has
	// manual_trigger = false: its daemon refuses runs and service control
	// the station starts, so it only runs on its own schedule or restart
	// policy. The zero value (Station tasks too) allows them.
	NoManualTrigger bool
	// DeletedAt is when a TOML task dropped out of its runner's runwisp.toml:
	// trashed, hidden from the task list, never fired or dispatched, revived
	// if the TOML declares it again, purged after the trash grace.
	DeletedAt *time.Time
	// TOMLSnapshot is the task's entry from the latest runner sync (an
	// opaque JSON copy taskmgmt reads back), the value an override resets to.
	TOMLSnapshot      json.RawMessage
	InputDefinition   InputDefinition
	InputValues       InputValues
	RetentionRuns     *int
	RetentionInterval *time.Duration
	UpdatedAt         time.Time
}

// Trashed reports whether the task dropped out of its runner's runwisp.toml.
func (t Task) Trashed() bool { return t.DeletedAt != nil }

// Override keys (OverriddenFields) that dispatch and retries read; taskmgmt
// declares the rest of the set.
const (
	OverrideScript        = "script"
	OverrideTimeout       = "timeout"
	OverrideEnv           = "env"
	OverrideGracefulStop  = "gracefulStop"
	OverrideLogMaxSize    = "logMaxSize"
	OverrideLogOnFull     = "logOnFull"
	OverrideFailures      = "failures"
	OverrideRestartPolicy = "restartPolicy"
)

// HasOverride reports whether key is in the task's override set.
func (t Task) HasOverride(key string) bool { return slices.Contains(t.OverriddenFields, key) }

// DaemonKnobs is t with only the per-run knobs (timeout, env, graceful stop,
// log cap, failures) the daemon should apply on top of its own definition. A
// TOML task's daemon runs it from its runwisp.toml, so only the station's
// overrides are sent; an echoed TOML env would also trip the daemon's
// station-dispatch gate for env. A Station task, or a TOML task whose
// script the station overrode (the daemon then builds the run from the
// dispatch alone), sends them all. Env and Timeout are nil unless they are
// sent: an empty env clears the TOML task's, a 0 timeout is none.
//
// Wherever Station supplies the env, the runner's variables and secrets are
// merged under the task's (RunEnv); Secrets go along with Env, still sealed,
// and are nil wherever Env isn't sent: on a runwisp.toml task they belong to
// the env override.
func (t Task) DaemonKnobs(runnerEnv, runnerSecrets map[string]string) Task {
	if t.Sync == nil || t.HasOverride(OverrideScript) {
		t.Env, t.Secrets = RunEnv(runnerEnv, runnerSecrets, t.Env, t.Secrets)
		return t
	}
	if !t.HasOverride(OverrideTimeout) {
		t.Timeout = nil
	} else if t.Timeout == nil {
		t.Timeout = new(0) // overridden to none: 0, as absent keeps the TOML's
	}
	if !t.HasOverride(OverrideEnv) {
		t.Env, t.Secrets = nil, nil
	} else if t.Env, t.Secrets = RunEnv(runnerEnv, runnerSecrets, t.Env, t.Secrets); t.Env == nil {
		t.Env = map[string]string{}
	}
	if !t.HasOverride(OverrideGracefulStop) {
		t.GracefulStop = nil
	}
	if !t.HasOverride(OverrideLogMaxSize) {
		t.LogMaxSize = nil
	}
	if !t.HasOverride(OverrideLogOnFull) {
		t.LogOnFull = ""
	}
	if !t.HasOverride(OverrideFailures) {
		t.Failures = nil
	}
	return t
}
