// Package memstate holds the in-memory state shared across modules:
// WakeIndex, ConcurrencyChecker, ConnectionRegistry (+ the stats readers it
// co-locates), IdempotencyStore, RunnerAuthCache, FirstCycles and NotifyDedup,
// plus the HTTP rate limiter. Each is a pure-Go map/slice guarded by a mutex.
//
// Consumers take the concrete types; the composition root builds one shared
// instance of each (ConnectionRegistry in particular is written by Hub and read
// by API/Scheduler, so all three share the single instance).
//
// Lossy on restart by design (sessions are the one exception and live in the
// platform DB, not here). A crash takes every module down at once, so the
// scheduler's boot recovery re-derives in-flight work: the wake index is
// rebuilt from the platform DB, concurrency counters are re-synced from the org
// DBs, and the connection registry repopulates as daemons reconnect.
//
// All TTLs are honored via lazy expiry: an entry past its deadline is treated as
// absent on the next read and dropped. Maps whose keys are typically never read
// again (one-shot idempotency keys, per-execution notify markers, per-IP rate
// windows) also sweep expired entries on write, at most once per interval, so
// they cannot grow without bound in a long-lived process. No background
// goroutine.
package memstate

import "time"

// sweepEvery gates the write-path expiry sweeps: the O(n) scan runs at most
// once per interval, so its cost amortizes away under load.
const sweepEvery = time.Minute

// sweepGate reports whether a sweep is due, recording now as the last sweep
// when it is. Guarded by its owner's mutex.
type sweepGate struct{ last time.Time }

func (g *sweepGate) due(now time.Time) bool {
	if now.Sub(g.last) < sweepEvery {
		return false
	}
	g.last = now
	return true
}

// clock is the time source every store closes over; tests override it to make
// TTL expiry deterministic. nil defaults to time.Now.
type clock func() time.Time

func orNow(c clock) clock {
	if c == nil {
		return time.Now
	}
	return c
}
