// Package offlinebackoff defers dispatch when no runner connection is live
// and reaps after enough deferred attempts: 1m → 5m → 30m → 1h → 6h → 24h cap;
// ~30 attempts → reaped (see docs/ARCHITECTURE.md, "Offline runners").
package offlinebackoff

import "time"

// Schedule is the back-off ladder. Index = number of prior deferrals.
// Once we walk past the end, the wait clamps at the last element (24h).
var Schedule = []time.Duration{
	1 * time.Minute,
	5 * time.Minute,
	30 * time.Minute,
	1 * time.Hour,
	6 * time.Hour,
	24 * time.Hour,
}

// MaxAttempts is the deferred-attempt threshold after which a still-pending
// execution is reaped (marked crashed/abandoned): about a month of 24h
// backoffs.
const MaxAttempts = 30

// NextDispatchAt computes when the (already deferred) execution should next
// try, given how many attempts have already happened. Pins to 24h once the
// ladder is exhausted.
func NextDispatchAt(attempts int, now time.Time) time.Time {
	if attempts < 0 {
		attempts = 0
	}
	idx := attempts
	if idx >= len(Schedule) {
		idx = len(Schedule) - 1
	}
	return now.Add(Schedule[idx])
}
