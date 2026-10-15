package memstate

import (
	"context"
	"sync"
	"time"
)

// RateLimiter is the in-memory fixed-window limiter satisfying
// httpx.RateLimiter: a per-(ip,bucket) counter that resets when its window
// lapses; a request is allowed while the post-increment count is ≤ limit,
// otherwise denied with the time left in the window.
type RateLimiter struct {
	mu        sync.Mutex
	windows   map[string]*rateWindow
	now       clock
	lastSweep time.Time
}

type rateWindow struct {
	count   int
	resetAt time.Time
}

// NewRateLimiter builds an empty limiter. now may be nil.
func NewRateLimiter(now clock) *RateLimiter {
	return &RateLimiter{windows: map[string]*rateWindow{}, now: orNow(now)}
}

// Allow increments the (ip, bucket) counter for the current window and reports
// whether the request is under limit; when denied, retryAfter is the time left
// in the window.
func (r *RateLimiter) Allow(_ context.Context, ip, bucket string, limit int, window time.Duration) (bool, time.Duration, error) {
	key := ip + "|" + bucket
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()

	r.sweep(now, window)

	w := r.windows[key]
	if w == nil || !now.Before(w.resetAt) {
		w = &rateWindow{resetAt: now.Add(window)}
		r.windows[key] = w
	}
	w.count++
	if w.count <= limit {
		return true, 0, nil
	}
	return false, w.resetAt.Sub(now), nil
}

// sweep drops lapsed windows so the map can't grow unboundedly with one-shot
// source IPs: a self-host binary exposed to the public internet would
// otherwise leak one permanent entry per distinct IP that ever hit a limited
// route. Gated to run at most once per window, so the O(n) scan is amortized
// away under load.
// A linear scan, fine at a typical client-IP count; swap for a
// min-heap by resetAt if a huge, hostile IP fan-out makes the scan cost bite.
func (r *RateLimiter) sweep(now time.Time, window time.Duration) {
	if now.Sub(r.lastSweep) < window {
		return
	}
	r.lastSweep = now
	for k, w := range r.windows {
		if !now.Before(w.resetAt) {
			delete(r.windows, k)
		}
	}
}
