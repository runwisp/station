package memstate

import (
	"context"
	"maps"
	"sync"
	"time"
)

// NotifyDedup backs the scheduler's notify dedup: outbound coalescing
// (increment + expiry), the per-(execution, sink) sent-marker (exists /
// set-with-TTL), and the claim/clear episode flags (runner outage, full
// queue). Loss-on-restart is acceptable: at worst a coalesced burst spanning a
// restart double-notifies, or a redelivered event re-sends a sink once.
type NotifyDedup struct {
	mu       sync.Mutex
	coalesce map[string]*coalesceEntry
	sent     map[string]time.Time // key → expiresAt
	now      clock
	sweep    sweepGate
}

type coalesceEntry struct {
	n         int64
	expiresAt time.Time
}

// NewNotifyDedup builds an empty dedup store. now may be nil.
func NewNotifyDedup(now clock) *NotifyDedup {
	return &NotifyDedup{
		coalesce: map[string]*coalesceEntry{},
		sent:     map[string]time.Time{},
		now:      orNow(now),
	}
}

// Coalesce increments the per-key counter, arming the window TTL on the first
// hit, and returns the running count. After the window lapses the counter
// resets to 1.
func (d *NotifyDedup) Coalesce(_ context.Context, key string, window time.Duration) (int64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	d.sweepLocked(now)
	e := d.coalesce[key]
	if e == nil || now.After(e.expiresAt) {
		d.coalesce[key] = &coalesceEntry{n: 1, expiresAt: now.Add(window)}
		return 1, nil
	}
	e.n++
	return e.n, nil
}

// WasSent reports whether the (execution, sink) delivery marker is still live.
func (d *NotifyDedup) WasSent(_ context.Context, key string) (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	exp, ok := d.sent[key]
	if !ok {
		return false, nil
	}
	if d.now().After(exp) {
		delete(d.sent, key)
		return false, nil
	}
	return true, nil
}

// ClaimSent sets a marker only if none is live, reporting whether this call
// set it.
func (d *NotifyDedup) ClaimSent(_ context.Context, key string, ttl time.Duration) (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	d.sweepLocked(now)
	if exp, ok := d.sent[key]; ok && !now.After(exp) {
		return false, nil
	}
	d.sent[key] = now.Add(ttl)
	return true, nil
}

// ClearSent drops a marker, reporting whether a live one existed (idempotent).
func (d *NotifyDedup) ClearSent(_ context.Context, key string) (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	exp, ok := d.sent[key]
	delete(d.sent, key)
	return ok && !d.now().After(exp), nil
}

// MarkSent records a served delivery with a bounded TTL (idempotent: re-marking
// just refreshes the deadline).
func (d *NotifyDedup) MarkSent(_ context.Context, key string, ttl time.Duration) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	d.sweepLocked(now)
	d.sent[key] = now.Add(ttl)
	return nil
}

// sweepLocked drops expired entries from both maps, at most once per
// sweepEvery: every execution leaves sent markers and coalesce keys that are
// never read again. Caller holds d.mu.
func (d *NotifyDedup) sweepLocked(now time.Time) {
	if !d.sweep.due(now) {
		return
	}
	maps.DeleteFunc(d.coalesce, func(_ string, e *coalesceEntry) bool { return now.After(e.expiresAt) })
	maps.DeleteFunc(d.sent, func(_ string, exp time.Time) bool { return now.After(exp) })
}
