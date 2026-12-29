package usagemgmt

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/usage"
)

const (
	// maxBigReads bounds the reads of many runners at once, one per org, so
	// their memory doesn't pile up.
	maxBigReads = 2
	// maxCachedCells bounds the memory of a cache: 8 bytes each, so 32 MB. The usage
	// of 500 runners takes up to a tenth of it. The last answer is kept at any size.
	maxCachedCells = 4 << 20
)

// maxAge is how long an answer for r is good for: a cell or less of it, and no
// longer than daemons take to report. Of the last day, only the expensive ones
// aren't of right now.
func maxAge(r usage.Range, many bool) time.Duration {
	switch {
	case r > usage.Day, r == usage.Day && many:
		return 5 * time.Minute
	case many:
		return 45 * time.Second // less than the dashboard's minute
	}
	return 0
}

// Usage reads what q covers.
func (s *Service) Usage(ctx context.Context, q Query) (Usage, error) {
	runners, tasks, err := s.covered(ctx, q)
	if err != nil {
		return Usage{}, err
	}
	many := len(runners) > manyRunners
	if !many {
		return s.read(ctx, q, runners, tasks)
	}
	key, err := cacheKey(q, runners, tasks)
	if err != nil {
		return Usage{}, err
	}
	if u, ok := s.cache.get(key, s.Clock.Now()); ok {
		return u, nil
	}
	leave, err := s.reads.Enter(ctx, q.OrgID)
	if err != nil {
		return Usage{}, err
	}
	defer leave()
	// Whoever was before in the line may have read the same.
	if u, ok := s.cache.get(key, s.Clock.Now()); ok {
		return u, nil
	}
	u, err := s.read(ctx, q, runners, tasks)
	if err == nil && u.MaxAge > 0 {
		now := s.Clock.Now()
		s.cache.put(key, u, now, now.Add(u.MaxAge))
	}
	return u, err
}

// cacheKey has everything the answer to q depends on besides the time, what the
// caller may see included.
func cacheKey(q Query, runners []string, tasks []domain.Task) (string, error) {
	seen := make([]bool, len(runners))
	for i, id := range runners {
		seen[i] = q.SeesRunner(id)
	}
	ids := make([]string, len(tasks))
	for i, t := range tasks {
		ids[i] = t.ID
	}
	key, err := json.Marshal([]any{q.OrgID, q.Range, q.Loc.String(), q.Scope, runners, seen, ids})
	sum := sha256.Sum256(key) // the ids of a large org are long
	return string(sum[:]), err
}

// cache keeps what was read of the orgs that are expensive to read. It is
// disposable: whatever isn't there is read again.
type cache struct {
	mu      sync.Mutex
	entries map[string]cached
	cells   int
}

type cached struct {
	Usage
	until time.Time
	cells int
}

// get returns what key has, with the age it has left. It is shared, so read only.
func (c *cache) get(key string, now time.Time) (Usage, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.entries[key]
	e.MaxAge = e.until.Sub(now)
	return e.Usage, e.MaxAge > 0
}

func (c *cache) put(key string, u Usage, now, until time.Time) {
	cells := 0
	for _, lines := range [][]Line{u.Runners, u.Tasks} {
		for _, l := range lines {
			cells += len(l.Seconds) + len(l.CoreSeconds) + len(l.MemoryTotal) + len(l.CPU) + len(l.Memory) + len(l.Peak) + len(l.Runs)
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	drop := func(key string) {
		c.cells -= c.entries[key].cells
		delete(c.entries, key)
	}
	drop(key)
	for k, e := range c.entries {
		if !now.Before(e.until) {
			drop(k)
		}
	}
	for k := range c.entries { // any will do
		if c.cells+cells <= maxCachedCells {
			break
		}
		drop(k)
	}
	if c.entries == nil {
		c.entries = map[string]cached{}
	}
	c.entries[key] = cached{u, until, cells}
	c.cells += cells
}
