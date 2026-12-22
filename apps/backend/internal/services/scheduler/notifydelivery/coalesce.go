package notifydelivery

// coalesceDecision is the outcome of an outbound coalescing check.
type coalesceDecision struct {
	deliver bool
	count   int // occurrences folded into this delivery (>=1 when deliver)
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
func (c *Consumer) decideOutbound(orgID, notifierID, fingerprint string) coalesceDecision {
	count := int(c.dedup.Coalesce(notifyCoalesceKey(orgID, notifierID+"|"+fingerprint), c.window))
	switch {
	case count == 1:
		return coalesceDecision{deliver: true, count: 1}
	case c.everyN > 1 && count%c.everyN == 0:
		return coalesceDecision{deliver: true, count: count}
	default:
		return coalesceDecision{deliver: false}
	}
}
