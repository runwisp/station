package memstate

import (
	"context"
	"sync"
	"time"
)

const (
	idemResponseTTL = 24 * time.Hour
	// idemInflightTTL bounds how long a reservation whose handler panicked or
	// returned without completing it can block retries of the same key.
	idemInflightTTL = time.Minute
	// Budget of the cache: past either cap a request runs without a
	// reservation or a cached replay, so a flood of distinct keys can't grow
	// memory without bound. Generous for any real client's retry traffic.
	idemMaxEntries = 10_000
	idemMaxBytes   = 64 << 20
	// idemMaxPerScope is one session's (or API token's) share of the
	// entries, so one caller can't use them all up for everyone.
	idemMaxPerScope = 500
)

// IdempotencyResponse is the cached response blob keyed by scope (the
// session or API token id) + key.
// Limited to the fields a typical mutating endpoint replays.
type IdempotencyResponse struct {
	StatusCode int
	Headers    map[string]string
	Body       []byte
	// Fingerprint identifies the request (method, path and a hash of the
	// body) that produced this
	// response, so a key accidentally reused on a different endpoint is
	// rejected instead of silently replaying an unrelated response.
	Fingerprint string
}

// BeginState is Begin's decision for a (scope, key) pair.
type BeginState int

const (
	// BeginProceed: the key is now reserved by this request. The caller must
	// run the handler and then Finish (cache or release).
	BeginProceed BeginState = iota
	// BeginReplay: a finished response is cached; replay it.
	BeginReplay
	// BeginInFlight: a concurrent request holds the reservation right now.
	BeginInFlight
)

// IdempotencyStore coordinates exactly-once execution of mutating requests
// bearing an Idempotency-Key: a per-(scope,key) map holding either an
// in-flight reservation or a cached response, each with its own TTL (lazy
// expiry, plus an amortized sweep on Begin). Loss-on-restart is acceptable: it only widens the
// 24h dedup window back to "no dedup" for keys retried across a restart.
type IdempotencyStore struct {
	mu      sync.Mutex
	entries map[string]*idemEntry
	bytes   int            // entry sizes (idemEntry.size)
	scopes  map[string]int // entries per scope
	now     clock
	sweep   sweepGate
}

type idemEntry struct {
	scope     string
	inflight  bool
	resp      IdempotencyResponse
	expiresAt time.Time
	size      int
}

func respSize(r IdempotencyResponse) int {
	n := len(r.Body) + len(r.Fingerprint)
	for k, v := range r.Headers {
		n += len(k) + len(v)
	}
	return n
}

// drop removes key k, releasing its share of the budgets.
func (s *IdempotencyStore) drop(k string) {
	if e, ok := s.entries[k]; ok {
		s.bytes -= e.size
		if s.scopes[e.scope]--; s.scopes[e.scope] <= 0 {
			delete(s.scopes, e.scope)
		}
		delete(s.entries, k)
	}
}

// NewIdempotencyStore builds an empty store. now may be nil.
func NewIdempotencyStore(now clock) *IdempotencyStore {
	return &IdempotencyStore{entries: map[string]*idemEntry{}, scopes: map[string]int{}, now: orNow(now)}
}

// Begin reserves the key (BeginProceed), replays a finished response
// (BeginReplay), or reports a live reservation (BeginInFlight): an atomic
// reserve-then-inspect under the lock.
func (s *IdempotencyStore) Begin(_ context.Context, userID, key string) (IdempotencyResponse, BeginState, error) {
	k := userID + "|" + key
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if s.sweep.due(now) {
		for k, e := range s.entries {
			if now.After(e.expiresAt) {
				s.drop(k)
			}
		}
	}

	if e, ok := s.entries[k]; ok && !now.After(e.expiresAt) {
		if e.inflight {
			return IdempotencyResponse{}, BeginInFlight, nil
		}
		return e.resp, BeginReplay, nil
	}
	// Absent or expired → reserve, unless the cache or the caller's share
	// is full: then the request runs undeduplicated (Finish finds no
	// reservation to fill). The key is the caller's, so it counts too.
	s.drop(k)
	if len(s.entries) >= idemMaxEntries || s.scopes[userID] >= idemMaxPerScope || s.bytes+len(k) > idemMaxBytes {
		return IdempotencyResponse{}, BeginProceed, nil
	}
	s.entries[k] = &idemEntry{scope: userID, inflight: true, expiresAt: now.Add(idemInflightTTL), size: len(k)}
	s.bytes += len(k)
	s.scopes[userID]++
	return IdempotencyResponse{}, BeginProceed, nil
}

// Finish caches resp for replay (cache=true) or releases the reservation so a
// retry re-executes (cache=false).
func (s *IdempotencyStore) Finish(_ context.Context, userID, key string, resp IdempotencyResponse, cache bool) error {
	k := userID + "|" + key
	s.mu.Lock()
	defer s.mu.Unlock()
	e, reserved := s.entries[k]
	size := len(k) + respSize(resp)
	if !cache || !reserved || !e.inflight || s.bytes-e.size+size > idemMaxBytes {
		s.drop(k)
		return nil
	}
	s.bytes += size - e.size
	e.inflight, e.resp, e.expiresAt, e.size = false, resp, s.now().Add(idemResponseTTL), size
	return nil
}
