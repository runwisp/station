package memstate

import (
	"context"
	"sync"
	"time"
)

// RunnerAuthEntry is a cached runner token row: what a handshake needs to
// authenticate it, never the token. SealedKey stays sealed; it is opened per
// handshake.
type RunnerAuthEntry struct {
	OrgID     string    `json:"orgId"`
	RunnerID  string    `json:"runnerId"`
	ExpiresAt time.Time `json:"expiresAt"`
	SealedKey string    `json:"sealedKey"`
}

// RunnerAuthCache memoizes positive runner-auth decisions so the hot path
// (Hub -> API -> per-org DB on every WS reconnect) skips the org-DB read on a
// hit: a tokenHash->entry map with per-entry TTL (lazy expiry). Entries are
// keyed by the SHA-256 digest of the presented token; the raw token never
// reaches the cache. Only positive decisions are stored; a miss falls through
// to the authoritative DB lookup, so loss-on-restart just means a cold cache
// that warms on the next reconnect.
type RunnerAuthCache struct {
	mu      sync.Mutex
	entries map[string]runnerAuthEntry
	now     clock
}

type runnerAuthEntry struct {
	entry     RunnerAuthEntry
	expiresAt time.Time
}

// NewRunnerAuthCache builds an empty cache. now may be nil.
func NewRunnerAuthCache(now clock) *RunnerAuthCache {
	return &RunnerAuthCache{entries: map[string]runnerAuthEntry{}, now: orNow(now)}
}

// Get returns the cached decision for tokenHash, or ok=false on a miss/expiry.
func (c *RunnerAuthCache) Get(_ context.Context, tokenHash string) (RunnerAuthEntry, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[tokenHash]
	if !ok {
		return RunnerAuthEntry{}, false, nil
	}
	if c.now().After(e.expiresAt) {
		delete(c.entries, tokenHash)
		return RunnerAuthEntry{}, false, nil
	}
	return e.entry, true, nil
}

// Set stores entry under tokenHash with the given TTL. Callers cap the TTL so
// a cached entry never outlives the token's own expiry. A non-positive ttl is
// a no-op (nothing worth caching).
func (c *RunnerAuthCache) Set(_ context.Context, tokenHash string, entry RunnerAuthEntry, ttl time.Duration) error {
	if ttl <= 0 {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[tokenHash] = runnerAuthEntry{entry: entry, expiresAt: c.now().Add(ttl)}
	return nil
}

// Del invalidates tokenHash immediately, on token revoke or runner delete, so
// revocation does not wait for the TTL.
func (c *RunnerAuthCache) Del(_ context.Context, tokenHash string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, tokenHash)
	return nil
}
