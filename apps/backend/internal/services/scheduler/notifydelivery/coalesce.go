package notifydelivery

import (
	"time"

	"github.com/runwisp/station-backend/internal/domain"
)

// coalesceDecision is the outcome of an outbound coalescing check.
type coalesceDecision struct {
	deliver bool
	count   int // occurrences folded into this delivery (>=1 when deliver)
}

// lateOfflineWindow folds the late runs of an offline runner over a day:
// runner.offline already told the outage, so what waits for it is one alert,
// not one per task as each comes due.
const lateOfflineWindow = 24 * time.Hour

// windowFor is how long repeats of the event fold together.
func (c *Consumer) windowFor(de deliveryEvent) time.Duration {
	if de.Kind == domain.KindRunLate && de.EndReason == LateRunnerOffline {
		return lateOfflineWindow
	}
	return c.window
}

// decideOutbound decides whether to deliver this event on the given notifier
// now. First-in-window delivers (count 1); every everyN-th repeat delivers with
// the running count; everything else is suppressed.
//
// There is deliberately NO window-close timer (the daemon's coalescer has one).
// The consumer keeps no per-fingerprint timers in memory (a restart would
// silently drop them), so a tail repeat that never reaches everyN is simply not
// delivered to outbound channels. The in-app inbox still records every
// occurrence, so nothing is lost from the persisted record.
func (c *Consumer) decideOutbound(notifierID, fingerprint string, de deliveryEvent) coalesceDecision {
	window := c.windowFor(de)
	count := int(c.dedup.Coalesce(notifyCoalesceKey(de.OrgID, notifierID+"|"+fingerprint), window))
	switch {
	case count == 1:
		return coalesceDecision{deliver: true, count: 1}
	case window != lateOfflineWindow && c.everyN > 1 && count%c.everyN == 0:
		return coalesceDecision{deliver: true, count: count}
	default:
		return coalesceDecision{deliver: false}
	}
}
