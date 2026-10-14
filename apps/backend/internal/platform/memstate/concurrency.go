package memstate

import (
	"context"
	"strings"
	"sync"
	"time"
)

// concCounterTTL is the leak backstop on every counter, refreshed by each
// successful claim, by releases that leave a counter >0, and by Sync. A counter
// whose Release was missed (a bug or an early return) dies within this horizon
// instead of bricking its task forever.
const concCounterTTL = 2 * time.Hour

// absentGrace is how long a counter Sync finds no slot-holding row for must
// have gone without a claim or release before Sync drops it. A claim made
// after the caller counted its rows (a concurrent cycle of the same org, between
// its TryClaim and the dispatch mark) is absent from those counts but real;
// the grace keeps it, and the org's next pass, with the row written, keeps it
// for good. A slot whose run vanished without a release (its task deleted
// mid-run) is freed on the first pass past the grace instead of holding a
// concurrencyLimit=1 runner for the whole TTL.
const absentGrace = 30 * time.Second

// ConcurrencyChecker is the per-runner and per-task slot counter pair: two
// counter maps guarded by one mutex, with atomic check-and-claim (so a
// half-claimed counter never leaks), decrement-not-below-zero, and lower-only
// Sync semantics. Counters start empty at boot, so the first Sync per org
// may also raise them: that is what makes executions still running on daemons
// across a station restart count toward their limits again.
type ConcurrencyChecker struct {
	mu     sync.Mutex
	runner map[string]*counter
	task   map[string]*counter
	synced map[string]bool // orgs that have had their first Sync
	now    clock
}

type counter struct {
	n         int
	expiresAt time.Time
}

// NewConcurrencyChecker builds an empty checker. now may be nil.
func NewConcurrencyChecker(now clock) *ConcurrencyChecker {
	return &ConcurrencyChecker{
		runner: map[string]*counter{},
		task:   map[string]*counter{},
		synced: map[string]bool{},
		now:    orNow(now),
	}
}

// live returns the counter's value, treating an expired entry as absent (0) and
// pruning it. Caller holds the mutex.
func (c *ConcurrencyChecker) live(m map[string]*counter, key string, now time.Time) int {
	e, ok := m[key]
	if !ok {
		return 0
	}
	if !e.expiresAt.IsZero() && now.After(e.expiresAt) {
		delete(m, key)
		return 0
	}
	return e.n
}

// TryClaim increments both counters iff neither would exceed its limit. Limits
// ≤ 0 mean unlimited. Successful claims refresh the TTL; refused claims do not.
func (c *ConcurrencyChecker) TryClaim(_ context.Context, orgID, runnerID, taskID string, runnerLimit, taskLimit int) (bool, error) {
	rk := orgID + "|" + runnerID
	tk := orgID + "|" + taskID
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()

	if runnerLimit > 0 && c.live(c.runner, rk, now) >= runnerLimit {
		return false, nil
	}
	if taskLimit > 0 && c.live(c.task, tk, now) >= taskLimit {
		return false, nil
	}
	c.bump(c.runner, rk, now)
	c.bump(c.task, tk, now)
	return true, nil
}

// bump increments a counter and refreshes its TTL. Caller holds the mutex.
func (c *ConcurrencyChecker) bump(m map[string]*counter, key string, now time.Time) {
	e := m[key]
	if e == nil {
		e = &counter{}
		m[key] = e
	}
	e.n++
	e.expiresAt = now.Add(concCounterTTL)
}

// Held returns the live runner and task counters, for tests and diagnostics.
func (c *ConcurrencyChecker) Held(orgID, runnerID, taskID string) (runner, task int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	return c.live(c.runner, orgID+"|"+runnerID, now), c.live(c.task, orgID+"|"+taskID, now)
}

// Release decrements both counters after a terminal event, never below zero; a counter that reaches
// zero is deleted, one left >0 has its TTL refreshed.
func (c *ConcurrencyChecker) Release(_ context.Context, orgID, runnerID, taskID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	c.dec(c.runner, orgID+"|"+runnerID, now)
	c.dec(c.task, orgID+"|"+taskID, now)
	return nil
}

func (c *ConcurrencyChecker) dec(m map[string]*counter, key string, now time.Time) {
	e := m[key]
	if e == nil {
		return
	}
	if e.n <= 1 {
		delete(m, key)
		return
	}
	e.n--
	e.expiresAt = now.Add(concCounterTTL)
}

