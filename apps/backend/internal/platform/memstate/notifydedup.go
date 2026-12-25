package memstate

import (
	"maps"
	"strings"
	"sync"
	"time"
)

// NotifyDedup backs the scheduler's notify dedup: outbound coalescing
// (increment + expiry), the per-(execution, sink) sent-marker (exists /
// set-with-TTL), the claim/clear episode flags (runner outage, full queue) and
// which way a channel's incident went last. Loss-on-restart is acceptable: at
// worst a coalesced burst spanning a restart double-notifies, or a redelivered
// event re-sends a sink once.
type NotifyDedup struct {
	mu       sync.Mutex
	coalesce map[string]*coalesceEntry
	sent     map[string]time.Time // key → expiresAt
	incident map[string]incidentEntry
	now      clock
	sweep    sweepGate
}

type coalesceEntry struct {
	n         int64
	expiresAt time.Time
}

// incidentEntry is what the latest event about an incident made of it.
type incidentEntry struct {
	open      bool
	at        time.Time // when that event happened
	expiresAt time.Time
}

// NewNotifyDedup builds an empty dedup store. now may be nil.
func NewNotifyDedup(now clock) *NotifyDedup {
	return &NotifyDedup{
		coalesce: map[string]*coalesceEntry{},
		sent:     map[string]time.Time{},
		incident: map[string]incidentEntry{},
		now:      orNow(now),
	}
}

// Coalesce increments the per-key counter, arming the window TTL on the first
// hit, and returns the running count. After the window lapses the counter
// resets to 1.
func (d *NotifyDedup) Coalesce(key string, window time.Duration) int64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	d.sweepLocked(now)
	e := d.coalesce[key]
	if e == nil || now.After(e.expiresAt) {
		d.coalesce[key] = &coalesceEntry{n: 1, expiresAt: now.Add(window)}
		return 1
	}
	e.n++
	return e.n
}

// Uncoalesce drops the per-key counter: the next hit counts as the first.
func (d *NotifyDedup) Uncoalesce(key string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.coalesce, key)
}

// UncoalescePrefix is Uncoalesce for every key that starts with prefix.
// ponytail: scans the live keys (a few minutes' worth), index them if that shows up.
func (d *NotifyDedup) UncoalescePrefix(prefix string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	maps.DeleteFunc(d.coalesce, func(key string, _ *coalesceEntry) bool { return strings.HasPrefix(key, prefix) })
}

// SetIncident records that an event of time at opened (or ended) the incident
// key, for ttl. It reports false, changing nothing, when a later event already
// did the opposite.
func (d *NotifyDedup) SetIncident(key string, open bool, at time.Time, ttl time.Duration) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	d.sweepLocked(now)
	if e, ok := d.incident[key]; ok && !now.After(e.expiresAt) && at.Before(e.at) {
		return e.open == open
	}
	d.incident[key] = incidentEntry{open: open, at: at, expiresAt: now.Add(ttl)}
	return true
}

// WasSent reports whether the (execution, sink) delivery marker is still live.
func (d *NotifyDedup) WasSent(key string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	exp, ok := d.sent[key]
	if !ok {
		return false
	}
	if d.now().After(exp) {
		delete(d.sent, key)
		return false
	}
	return true
}

// ClaimSent sets a marker only if none is live, reporting whether this call
// set it.
func (d *NotifyDedup) ClaimSent(key string, ttl time.Duration) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	d.sweepLocked(now)
	if exp, ok := d.sent[key]; ok && !now.After(exp) {
		return false
	}
	d.sent[key] = now.Add(ttl)
	return true
}

// ClearSent drops a marker, reporting whether a live one existed (idempotent).
func (d *NotifyDedup) ClearSent(key string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	exp, ok := d.sent[key]
	delete(d.sent, key)
	return ok && !d.now().After(exp)
}

// MarkSent records a served delivery with a bounded TTL (idempotent: re-marking
// just refreshes the deadline).
func (d *NotifyDedup) MarkSent(key string, ttl time.Duration) {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	d.sweepLocked(now)
	d.sent[key] = now.Add(ttl)
}

// sweepLocked drops expired entries from the maps, at most once per
// sweepEvery: every execution leaves sent markers and coalesce keys that are
// never read again. Caller holds d.mu.
func (d *NotifyDedup) sweepLocked(now time.Time) {
	if !d.sweep.due(now) {
		return
	}
	maps.DeleteFunc(d.coalesce, func(_ string, e *coalesceEntry) bool { return now.After(e.expiresAt) })
	maps.DeleteFunc(d.incident, func(_ string, e incidentEntry) bool { return now.After(e.expiresAt) })
	maps.DeleteFunc(d.sent, func(_ string, exp time.Time) bool { return now.After(exp) })
}
