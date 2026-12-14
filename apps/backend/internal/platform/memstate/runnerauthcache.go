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
	// expired maps org\x00runner to when a daemon last presented the
	// runner's expired token (NoteExpiredToken).
	expired map[string]time.Time
	// deleted maps a token hash to when Del dropped it. Set skips it for
	// delHold: a lookup that read the token row just before a revoke would
	// otherwise put it back for a whole TTL.
	deleted map[string]time.Time
}

// delHold is how long Del keeps refusing to re-cache a token: far longer
// than one auth lookup can take.
const delHold = time.Hour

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
	if at, ok := c.deleted[tokenHash]; ok && c.now().Sub(at) < delHold {
		return nil
	}
	c.entries[tokenHash] = runnerAuthEntry{entry: entry, expiresAt: c.now().Add(ttl)}
	return nil
}

// NoteExpiredToken records that a daemon proved it holds one of runnerID's
// tokens, but an expired one, so the runner's page can say why it stays
// offline. Disposable: a restart forgets it until the daemon retries.
// Bounded by the runners whose expired token is still in use: only a daemon
// holding the token's key gets this far.
func (c *RunnerAuthCache) NoteExpiredToken(orgID, runnerID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.expired == nil {
		c.expired = map[string]time.Time{}
	}
	c.expired[orgID+"\x00"+runnerID] = c.now()
}

// ExpiredTokenAt is when NoteExpiredToken last saw runnerID's expired token.
func (c *RunnerAuthCache) ExpiredTokenAt(orgID, runnerID string) (time.Time, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	at, ok := c.expired[orgID+"\x00"+runnerID]
	return at, ok
}

// Dropped reports whether tokenHash was dropped (Del) within delHold. The hub
// checks its sockets against it, in case the disconnect it was sent got lost.
func (c *RunnerAuthCache) Dropped(tokenHash string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	at, ok := c.deleted[tokenHash]
	return ok && c.now().Sub(at) < delHold
}

// Del invalidates tokenHash immediately, on token revoke or runner delete, so
// revocation does not wait for the TTL, and keeps it out of the cache for
// delHold. A token dropped while still valid only goes uncached (each
// handshake reads the DB) for that long.
func (c *RunnerAuthCache) Del(_ context.Context, tokenHash string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, tokenHash)
	now := c.now()
	for h, at := range c.deleted {
		if now.Sub(at) >= delHold {
			delete(c.deleted, h)
		}
	}
	if c.deleted == nil {
		c.deleted = map[string]time.Time{}
	}
	c.deleted[tokenHash] = now
	return nil
}
