package memstate

import (
	"container/heap"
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
//
// It is a min-heap, so the worker loop's Next and Claim cost the same however
// many idle orgs the index holds.
type WakeIndex struct {
	mu   sync.Mutex
	orgs map[string]*wakeEntry
	heap wakeHeap
}

type wakeEntry struct {
	orgID string
	at    int64
	pos   int // index in the heap
}

// wakeHeap orders by wake time (most overdue first), then by id for
// determinism.
type wakeHeap []*wakeEntry

func (h wakeHeap) Len() int { return len(h) }

func (h wakeHeap) Less(i, j int) bool {
	if h[i].at != h[j].at {
		return h[i].at < h[j].at
	}
	return h[i].orgID < h[j].orgID
}

func (h wakeHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].pos, h[j].pos = i, j
}

func (h *wakeHeap) Push(x any) {
	e := x.(*wakeEntry)
	e.pos = len(*h)
	*h = append(*h, e)
}

func (h *wakeHeap) Pop() any {
	last := len(*h) - 1
	e := (*h)[last]
	(*h)[last] = nil
	*h = (*h)[:last]
	return e
}

// NewWakeIndex builds an empty index.
func NewWakeIndex() *WakeIndex {
	return &WakeIndex{orgs: map[string]*wakeEntry{}}
}

// set moves the org to atMs, adding it if it's missing. Callers hold mu.
func (w *WakeIndex) set(orgID string, atMs int64) {
	if e, ok := w.orgs[orgID]; ok {
		e.at = atMs
		heap.Fix(&w.heap, e.pos)
		return
	}
	e := &wakeEntry{orgID: orgID, at: atMs}
	w.orgs[orgID] = e
	heap.Push(&w.heap, e)
}

// Schedule sets the org's wake at exactly atMs (overwrites any existing).
func (w *WakeIndex) Schedule(orgID string, atMs int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.set(orgID, atMs)
}

// Bump is lower-only: insert a missing org, or lower an existing score, but
// never push a score later. Event-driven wake-ups use it so an early trigger
// never gets pushed back by a later one.
func (w *WakeIndex) Bump(orgID string, atMs int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if e, ok := w.orgs[orgID]; !ok || atMs < e.at {
		w.set(orgID, atMs)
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
	// Out of the heap first, leased after: one claim never returns an org twice.
	for len(due) < max && len(w.heap) > 0 && w.heap[0].at <= nowMs {
		due = append(due, heap.Pop(&w.heap).(*wakeEntry).orgID)
	}
	for _, id := range due {
		e := w.orgs[id]
		e.at = leaseExpiry
		heap.Push(&w.heap, e)
	}
	return due, leaseExpiry
}

// Park ends a claim: set the org's score to nextWakeMs iff it still equals
// leaseExpiryMs. A score lowered by a concurrent Bump mid-cycle is left so the
// fresh event re-surfaces promptly.
func (w *WakeIndex) Park(orgID string, leaseExpiryMs, nextWakeMs int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if e, ok := w.orgs[orgID]; ok && e.at == leaseExpiryMs {
		w.set(orgID, nextWakeMs)
	}
}

// EnsureMembers adds any missing orgIds at atMs; present members keep their
// score. The scheduler's wake seeder uses it to fill the index at boot and to
// add orgs that are missing from it.
func (w *WakeIndex) EnsureMembers(orgIDs []string, atMs int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, id := range orgIDs {
		if _, ok := w.orgs[id]; !ok {
			w.set(id, atMs)
		}
	}
}

// Next returns the earliest wake (ms) of any org, and false when the index is
// empty.
func (w *WakeIndex) Next() (int64, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.heap) == 0 {
		return 0, false
	}
	return w.heap[0].at, true
}

// Score returns the org's next wake (ms) and whether the org is in the index.
func (w *WakeIndex) Score(orgID string) (int64, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	e, ok := w.orgs[orgID]
	if !ok {
		return 0, false
	}
	return e.at, true
}

// Remove drops the org, for an org that no longer exists. A later Schedule,
// Bump or EnsureMembers adds it back.
func (w *WakeIndex) Remove(orgID string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if e, ok := w.orgs[orgID]; ok {
		heap.Remove(&w.heap, e.pos)
		delete(w.orgs, orgID)
	}
}
