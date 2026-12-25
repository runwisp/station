package memstate

import (
	"sort"
	"sync"
	"time"
)

// wakeLeaseTTL is how far in the future a claimed org is parked. A cycle that
// has not parked it by then (it overran or returned early) lets the next
// Claim pick it up again.
const wakeLeaseTTL = 90 * time.Second

// WakeIndex is the wake index driving the scheduler's worker loop: one score
// (next wake, in ms) per org, with wake-if-earlier / claim-lease / park-CAS
// semantics. Callers pass the time in; the scheduler seeder rebuilds it from
// the platform DB on boot, so loss-on-restart is benign.
type WakeIndex struct {
	mu    sync.Mutex
	score map[string]int64
}

// NewWakeIndex builds an empty index.
func NewWakeIndex() *WakeIndex {
	return &WakeIndex{score: map[string]int64{}}
}

// Schedule sets the org's wake at exactly atMs (overwrites any existing).
func (w *WakeIndex) Schedule(orgID string, atMs int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.score[orgID] = atMs
}

// Bump is lower-only: insert a missing org, or lower an existing score, but
// never push a score later. Event-driven wake-ups use it so an early trigger
// never gets pushed back by a later one.
func (w *WakeIndex) Bump(orgID string, atMs int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if cur, ok := w.score[orgID]; !ok || atMs < cur {
		w.score[orgID] = atMs
	}
}

// Claim leases up to max orgs whose score is <= nowMs by parking them at
// nowMs+wakeLeaseTTL, most overdue first. Members are never removed, so a
// claimed org is skipped by concurrent claims while its cycle runs, and one
// whose cycle never parks it resurfaces when the lease lapses. A concurrent
// Bump may deliberately resurface a claimed org early, so two cycles can
// process one org at once (one overran its lease); all processing behind a
// claim must stay idempotent.
func (w *WakeIndex) Claim(nowMs int64, max int) (ids []string, leaseExpiryMs int64) {
	if max <= 0 {
		max = 1
	}
	leaseExpiry := nowMs + wakeLeaseTTL.Milliseconds()
	w.mu.Lock()
	defer w.mu.Unlock()

	due := make([]string, 0)
	for id, s := range w.score {
		if s <= nowMs {
			due = append(due, id)
		}
	}
	// Lowest score first (most overdue); stable tie-break by id for determinism.
	sort.Slice(due, func(i, j int) bool {
		if w.score[due[i]] != w.score[due[j]] {
			return w.score[due[i]] < w.score[due[j]]
		}
		return due[i] < due[j]
	})
	if len(due) > max {
		due = due[:max]
	}
	for _, id := range due {
		w.score[id] = leaseExpiry
	}
	return due, leaseExpiry
}

// Park ends a claim: set the org's score to nextWakeMs iff it still equals
// leaseExpiryMs. A score lowered by a concurrent Bump mid-cycle is left so the
// fresh event re-surfaces promptly.
func (w *WakeIndex) Park(orgID string, leaseExpiryMs, nextWakeMs int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.score[orgID] == leaseExpiryMs {
		w.score[orgID] = nextWakeMs
	}
}

// EnsureMembers adds any missing orgIds at atMs; present members keep their
// score. The scheduler's wake seeder uses it to fill the index at boot and to
// add orgs that are missing from it.
func (w *WakeIndex) EnsureMembers(orgIDs []string, atMs int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, id := range orgIDs {
		if _, ok := w.score[id]; !ok {
			w.score[id] = atMs
		}
	}
}

// Next returns the earliest wake (ms) of any org, and false when the index is
// empty.
func (w *WakeIndex) Next() (int64, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	first, ok := int64(0), false
	for _, at := range w.score {
		if !ok || at < first {
			first, ok = at, true
		}
	}
	return first, ok
}

// Score returns the org's next wake (ms) and whether the org is in the index.
func (w *WakeIndex) Score(orgID string) (int64, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	at, ok := w.score[orgID]
	return at, ok
}

// Remove drops the org, for an org that no longer exists. A later Schedule,
// Bump or EnsureMembers adds it back.
func (w *WakeIndex) Remove(orgID string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.score, orgID)
}
