// Package retry computes retry backoff and decides if a terminal execution
// should fan out a retry row.
package retry

import (
	"github.com/runwisp/station-backend/internal/domain"
)

const (
	// DefaultRetryDelayMs is used when task.RetryDelay is unset or ≤ 0.
	DefaultRetryDelayMs = 5_000
	// MaxRetryDelayMs caps every backoff curve so a single retry can't park
	// for more than 5 minutes.
	MaxRetryDelayMs = 300_000
)

// Backoff returns the delay (in ms) for retry attempt `attempt` (0-indexed),
// based on the curve `b`. Linear: delay*(attempt+1). Exponential:
// delay*2^attempt. Anything else falls back to a constant delay. delay ≤ 0
// returns 0 unconditionally.
func Backoff(delayMs int, b *domain.RetryBackoff, attempt int) int {
	if delayMs <= 0 {
		return 0
	}
	if attempt < 0 {
		attempt = 0
	}
	if b == nil {
		return capDelay(delayMs)
	}
	switch *b {
	case domain.RetryBackoffLinear:
		return capDelay(delayMs * (attempt + 1))
	case domain.RetryBackoffExponential:
		v := delayMs
		for i := 0; i < attempt; i++ {
			v *= 2
			if v >= MaxRetryDelayMs {
				return MaxRetryDelayMs
			}
		}
		return capDelay(v)
	default:
		return capDelay(delayMs)
	}
}

func capDelay(v int) int {
	if v > MaxRetryDelayMs {
		return MaxRetryDelayMs
	}
	return v
}

// ShouldRetry decides if a terminal execution should fan out one more retry.
//
//	"never"      → false (no retries)
//	"always"     → attempt < maxRetries
//	"on-failure" → attempt < maxRetries && the run failed
//
// failed comes from Failed; a stopped run is never retried under any policy,
// even if the task's failures list counts it: an operator stop is not a
// failure to recover from.
//
// Empty/unrecognized restartPolicy collapses to "on-failure", the default.
func ShouldRetry(restartPolicy domain.RestartPolicy, terminalStatus domain.ExecutionStatus, failed bool, attempt, maxRetries int) bool {
	if maxRetries <= 0 {
		return false
	}
	if attempt >= maxRetries || terminalStatus == domain.ExecutionStatusStopped {
		return false
	}
	switch restartPolicy {
	case domain.RestartNever:
		return false
	case domain.RestartAlways:
		return true
	default:
		// on-failure or unknown
		return failed
	}
}

// Failed decides whether a terminal execution counts as a failure for retry.
// The daemon's `failures` verdict (isFailure) wins when reported. Without one
// (old daemon, Station-side reaper, stop timeout) a timeout is judged by the
// task's `failures` list (the reaper's crashed/timeout row included) and
// anything else by status != ok.
func Failed(task domain.Task, status domain.ExecutionStatus, endReason domain.EndReason, isFailure *bool) bool {
	if isFailure != nil {
		return *isFailure
	}
	if status == domain.ExecutionStatusTimeout || endReason == domain.EndReasonTimeout {
		return task.FailsOn("timeout")
	}
	return status != domain.ExecutionStatusOK
}
