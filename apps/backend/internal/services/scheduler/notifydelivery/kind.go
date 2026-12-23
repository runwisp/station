// Package notifydelivery is the scheduler-owned notification delivery
// consumer. It subscribes to events.notification.*.raised (published by the
// terminal state path), derives the public kind + severity, matches the org's
// routes, coalesces, and fans out to the configured channels (webhook, slack,
// discord, teams, pagerduty, telegram, smtp, in-app).
//
// It lives in the scheduler because that is where the terminal event source is
// (statewriter.applyTerminal). All coalescing state lives in the notify dedup
// store (outbound) or the per-org DB (in-app), never in consumer-local memory.
package notifydelivery

import (
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
)

// severityRank orders severities for the route min-severity comparison.
var severityRank = map[domain.Severity]int{
	domain.SevInfo:  0,
	domain.SevWarn:  1,
	domain.SevError: 2,
}

// kindSeverity is the severity of every explicit-Kind notification. The
// execution-terminal kinds are derived per status in kindSeverityFor instead.
var kindSeverity = map[domain.NotificationKind]domain.Severity{
	domain.KindRunQueueFull:        domain.SevWarn,
	domain.KindRunLate:             domain.SevWarn,
	domain.KindRunLongRunning:      domain.SevWarn,
	domain.KindRunStarted:          domain.SevInfo,
	domain.KindServiceFatal:        domain.SevError,
	domain.KindServiceDegraded:     domain.SevWarn,
	domain.KindServiceRecovered:    domain.SevInfo,
	domain.KindRunnerOffline:       domain.SevError,
	domain.KindRunnerOnline:        domain.SevInfo,
	domain.KindRunnerTokenExpiring: domain.SevWarn,
	domain.KindRunRecovered:        domain.SevInfo,
	domain.KindCheckInFailed:       domain.SevError,
	domain.KindCheckInMissed:       domain.SevError,
	domain.KindCheckInRecovered:    domain.SevInfo,
	domain.KindMachineMissed:       domain.SevError,
	domain.KindMachineRecovered:    domain.SevInfo,
}

// Why a run hasn't started: a run.late event's EndReason.
const (
	LateRunnerOffline = "runner-offline"
	LateQueued        = "queued"
	LateSentToRunner  = "sent-to-runner"
)

// resolves lists the inbox kinds each all-clear kind resolves for its task
// (a runner's own rows for runner.online). The first of a list names the
// incident in PagerDuty (deliveryEvent.incident): changing it would leave the
// open ones behind.
var resolves = map[domain.NotificationKind][]string{
	domain.KindRunRecovered: {
		string(domain.KindRunFailed), string(domain.KindRunTimeout),
		string(domain.KindRunCrashed), string(domain.KindRunMissed),
	},
	domain.KindServiceRecovered: {string(domain.KindServiceFatal), string(domain.KindServiceDegraded)},
	domain.KindRunnerOnline:     {string(domain.KindRunnerOffline)},
	domain.KindCheckInRecovered: {string(domain.KindCheckInFailed), string(domain.KindCheckInMissed)},
	domain.KindMachineRecovered: {string(domain.KindMachineMissed)},
}

// kindSeverityFor derives the public notification kind + severity of a raised
// event. An explicit Kind wins (unknown kinds from a newer producer are dropped);
// otherwise a terminal execution status maps to its run.* kind. The bool is
// false for non-terminal/unmapped statuses (the event is then dropped). Mirrors
// the daemon's run.* kinds so station is a feature superset.
func kindSeverityFor(ev msg.NotificationRaisedEvent) (domain.NotificationKind, domain.Severity, bool) {
	kind, sev, ok := baseKindSeverity(ev)
	// The daemon's `failures` verdict, when reported, decides failure-ness the
	// way its own notifier does: a classified failure is an error, and an
	// error the task's policy excludes is only a warning.
	if ok && ev.Kind == "" && ev.IsFailure != nil {
		if *ev.IsFailure {
			sev = domain.SevError
		} else if sev == domain.SevError {
			sev = domain.SevWarn
		}
	}
	return kind, sev, ok
}

func baseKindSeverity(ev msg.NotificationRaisedEvent) (domain.NotificationKind, domain.Severity, bool) {
	if ev.Kind != "" {
		sev, ok := kindSeverity[domain.NotificationKind(ev.Kind)]
		return domain.NotificationKind(ev.Kind), sev, ok
	}
	status := domain.ExecutionStatus(ev.Status)
	// A pending execution reaped after exhausting its offline-backoff attempts
	// (terminalized crashed/abandoned by the dispatcher) never ran at all, so
	// it is run.missed rather than run.crashed.
	if status == domain.ExecutionStatusCrashed && domain.EndReason(ev.EndReason) == domain.EndReasonAbandoned {
		return domain.KindRunMissed, domain.SevWarn, true
	}
	switch status {
	case domain.ExecutionStatusOK:
		return domain.KindRunSucceeded, domain.SevInfo, true
	case domain.ExecutionStatusErr:
		return domain.KindRunFailed, domain.SevError, true
	case domain.ExecutionStatusTimeout:
		return domain.KindRunTimeout, domain.SevWarn, true
	case domain.ExecutionStatusCrashed:
		return domain.KindRunCrashed, domain.SevError, true
	case domain.ExecutionStatusStopped:
		return domain.KindRunStopped, domain.SevInfo, true
	default:
		return "", "", false
	}
}
