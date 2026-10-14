package memstate

import (
	"sync"
	"time"
)

// FirstCycles is the scheduler worker's memory of when it first processed
// each org in this process, and whether the org's connections this process
// never saw have been reconciled since. A daemon connected before an org's
// first cycle reached a socket this process never had, so its disconnect
// event, if any, never arrives here: the org gets the disconnect grace from
// its first cycle, and after it those connections are reconciled once.
//
// Losing an entry (a restart, or Forget) only means the org's next cycle
// counts as a first one again.
type FirstCycles struct {
	mu    sync.Mutex
	seen  map[string]time.Time
	swept map[string]bool
}

// NewFirstCycles returns an empty FirstCycles.
func NewFirstCycles() *FirstCycles {
	return &FirstCycles{seen: map[string]time.Time{}, swept: map[string]bool{}}
}

// Begin records now as orgID's first cycle when it has none and returns
// that first cycle, the org's reconcile point (first cycle + grace), and
// whether this cycle must sweep the unseen connections. The sweep is claimed
// here, so an overlapping cycle of the same org does not run it too.
func (f *FirstCycles) Begin(orgID string, now time.Time, grace time.Duration) (first, reconcileAt time.Time, sweep bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	first, ok := f.seen[orgID]
	if !ok {
		first = now
		f.seen[orgID] = first
	}
	reconcileAt = first.Add(grace)
	if !now.Before(reconcileAt) && !f.swept[orgID] {
		f.swept[orgID] = true
		sweep = true
	}
	return first, reconcileAt, sweep
}

// Retry hands back a sweep claimed by Begin, so the next cycle runs it again.
func (f *FirstCycles) Retry(orgID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.swept, orgID)
}

// Forget drops orgID's entries, for an org this process no longer runs (it
// was deleted).
func (f *FirstCycles) Forget(orgID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.seen, orgID)
	delete(f.swept, orgID)
}
