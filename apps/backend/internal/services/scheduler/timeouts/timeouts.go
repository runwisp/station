// Package timeouts owns the deadline math for executions: dispatch time +
// task timeout + grace = expected_terminal_by. The reconciliation that flips
// `running` rows whose deadline has passed lives in worker.processOrg.
package timeouts

import "time"

// ExpectedTerminalGrace is the slack added on top of the task's timeout
// before scheduler treats a `running` row as crashed.
const ExpectedTerminalGrace = 30 * time.Second

// ContainerBuildGrace is extra slack on a container run's deadline: the
// daemon builds the image before it starts the task's timeout, so a cold
// build would otherwise outlive the deadline of a run that is fine.
// ponytail: a fixed allowance; a daemon "build done" update would let the
// deadline start at the container's start instead.
const ContainerBuildGrace = 30 * time.Minute

// AckTimeout is how long a dispatched execution may sit unacked before the
// scheduler re-publishes the dispatch cmd (or terminalizes when the
// re-dispatch budget is spent). It is also the delivery slack of the stop
// deadline (see StopDeadline).
const AckTimeout = 15 * time.Second

// DefaultGracefulStop is the daemon's SIGTERM -> SIGKILL window for a task
// that sets no gracefulStop (the daemon's config.DefaultGracefulStop).
const DefaultGracefulStop = 5 * time.Second

// MaxAckRedispatch caps re-publishes of the dispatch cmd for an unacked
// execution. After this many extra attempts the row terminalizes
// err/dispatch-timeout.
const MaxAckRedispatch = 2

// DeadlineFor computes expected_terminal_by = now + taskTimeoutMs + the
// task's gracefulStop + ExpectedTerminalGrace. The daemon only signals the
// process at the timeout and may wait gracefulStop before it kills it and
// reports, so a deadline without it would crash (and free the slot of) a run
// still inside the shutdown window the task asked for. A task with no
// timeout (nil or <= 0) gets no deadline: it may run as long as it likes, and
// the disconnect reconcile, not the reaper, ends it if its runner goes away.
func DeadlineFor(now time.Time, taskTimeoutMs, gracefulStopMs *int) *time.Time {
	if taskTimeoutMs == nil || *taskTimeoutMs <= 0 {
		return nil
	}
	at := now.Add(time.Duration(*taskTimeoutMs)*time.Millisecond + gracefulStop(gracefulStopMs) + ExpectedTerminalGrace)
	return &at
}

// StopDeadline is when a `stopping` execution is given up on: now +
// AckTimeout (the stop reaching the daemon and its terminal report coming
// back) + the task's gracefulStop in milliseconds (how long the daemon waits
// for the process to exit before killing it; nil or <= 0 means the daemon's
// default). If the daemon reports no terminal state by then, the sweep ends
// the row stopped/abandoned. A fixed deadline would abandon a run that is
// still shutting down within the window the task asked for.
func StopDeadline(now time.Time, gracefulStopMs *int) time.Time {
	return now.Add(AckTimeout + gracefulStop(gracefulStopMs))
}

// gracefulStop is the task's SIGTERM -> SIGKILL window, or the daemon's
// default when it sets none (nil or <= 0).
func gracefulStop(ms *int) time.Duration {
	if ms != nil && *ms > 0 {
		return time.Duration(*ms) * time.Millisecond
	}
	return DefaultGracefulStop
}
