package logsearch

import (
	"context"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/ptr"
)

// An org-wide search streams three events: a SourceEvent whenever a source
// (one runner, or the stored-log index) moves on, a HitsEvent per batch of
// new hits, and one DoneEvent at the end. Their names are the SSE `event:`.
const (
	EventSource = "source"
	EventHits   = "hits"
	EventDone   = "done"
)

// SourceRunner names a runner's local logs as a source.
const SourceRunner = "runner"

// Source states.
const (
	StateSearching   = "searching"
	StateDone        = "done"
	StateNotSearched = "not_searched"
	StateTimeout     = "timeout"
	StateError       = "error"
)

// ReasonOffline is why a runner with no daemon connected was not searched.
const ReasonOffline = "offline"

// DefaultMaxHits is how many hits one search returns at most.
const DefaultMaxHits = 500

// Hit is one matching line of a run the caller may read, with its context.
type Hit struct {
	RunID    string `json:"runId"`
	TaskID   string `json:"taskId"`
	TaskName string `json:"taskName"`
	RunnerID string `json:"runnerId"`
	// TaskCounter is the run's number within its task, 0 when it has none.
	TaskCounter int64         `json:"taskCounter,omitempty"`
	StartedAt   *time.Time    `json:"startedAt,omitempty"`
	Line        msg.LogLine   `json:"line"`
	Before      []msg.LogLine `json:"before"`
	After       []msg.LogLine `json:"after"`
}

// SourceEvent is where one source stands. RunnerID and Name are set for a
// runner (whose name is its ID), Reason for one not searched or failed, and
// Days for the stored logs, which are searched a day at a time and can't
// count their runs up front.
type SourceEvent struct {
	Source   string              `json:"source"`
	RunnerID string              `json:"runnerId,omitempty"`
	Name     string              `json:"name,omitempty"`
	State    string              `json:"state"`
	Reason   string              `json:"reason,omitempty"`
	Code     string              `json:"code,omitempty"`
	Progress msg.LogGrepProgress `json:"progress"`
	Days     *DayProgress        `json:"days,omitempty"`
}

// DayProgress counts the days of stored logs searched.
type DayProgress struct {
	Scanned int `json:"scanned"`
	Total   int `json:"total"`
}

// HitsEvent is a batch of new hits from one source.
type HitsEvent struct {
	Source   string `json:"source"`
	RunnerID string `json:"runnerId,omitempty"`
	Hits     []Hit  `json:"hits"`
}

// DoneEvent ends the search. Truncated means there may be more hits than it
// returned: the cap was reached, a source stopped at its own limit, or time
// ran out.
// Next, when set, is the cursor of the next page of stored logs (cursor.go).
type DoneEvent struct {
	Truncated bool   `json:"truncated"`
	ElapsedMs int64  `json:"elapsedMs"`
	Next      string `json:"next,omitempty"`
}

// Source is one producer of an org-wide search's results, such as
// SearchRunners. It feeds m until it is done or ctx ends, reports its own
// failures as SourceEvents, and returns whether its results may be
// incomplete.
type Source func(ctx context.Context, req Request, m *Merger) (truncated bool)

// Run runs the sources side by side on m and returns once all are done,
// with whether the result may be incomplete.
func Run(ctx context.Context, req Request, m *Merger, sources ...Source) bool {
	var (
		wg        sync.WaitGroup
		mu        sync.Mutex
		truncated bool
	)
	for _, src := range sources {
		wg.Go(func() {
			if src(ctx, req, m) {
				mu.Lock()
				truncated = true
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	return truncated || m.Full()
}

// Merger is where the sources of one search meet: each hands it its source
// states and hits, and it emits them as one stream. It keeps the first hit
// of each (run, line) and drops later copies, so two sources may report the
// same line. At the cap it drops the rest and calls cancel, which every
// source watches (through its context) to wind down. emit runs under the
// Merger's lock, one event at a time.
type Merger struct {
	emit   func(event string, data any)
	cancel context.CancelFunc
	max    int

	mu   sync.Mutex
	seen map[hitKey]struct{}
	next *IndexCursor
}

type hitKey struct {
	runID string
	n     int64
}

// NewMerger returns a Merger that keeps at most max hits and calls cancel
// once it has them.
func NewMerger(max int, cancel context.CancelFunc, emit func(event string, data any)) *Merger {
	return &Merger{emit: emit, cancel: cancel, max: max, seen: map[hitKey]struct{}{}}
}

// Source emits a source state.
func (m *Merger) Source(ev SourceEvent) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.emit(EventSource, ev)
}

// Hits emits the hits not seen before, up to the cap.
func (m *Merger) Hits(source, runnerID string, hits []Hit) {
	m.mu.Lock()
	defer m.mu.Unlock()
	kept := make([]Hit, 0, len(hits))
	for _, h := range hits {
		if len(m.seen) >= m.max {
			break
		}
		k := hitKey{h.RunID, h.Line.N}
		if _, dup := m.seen[k]; dup {
			continue
		}
		m.seen[k] = struct{}{}
		h.Before, h.After = ptr.OrEmpty(h.Before), ptr.OrEmpty(h.After)
		kept = append(kept, h)
	}
	if len(kept) > 0 {
		m.emit(EventHits, HitsEvent{Source: source, RunnerID: runnerID, Hits: kept})
	}
	if len(m.seen) >= m.max {
		m.cancel()
	}
}

// SetNext records where the next page of stored logs starts.
func (m *Merger) SetNext(c IndexCursor) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.next = &c
}

// Next is the cursor SetNext recorded, "" for none.
func (m *Merger) Next() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.next == nil {
		return ""
	}
	return m.next.String()
}

// Full reports whether the cap was reached.
func (m *Merger) Full() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.seen) >= m.max
}
