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
// LastExitCode is nil when the instance has not exited yet.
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
// (runner, service task). TaskID is the station task ID for a station-declared
// service, the bare name for a TOML one. ReportedAt is stamped station-side on write so a
// reader can judge freshness independent of the daemon clock.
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

