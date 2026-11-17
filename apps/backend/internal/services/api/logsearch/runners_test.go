package logsearch

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/logindex"
	"github.com/runwisp/station-backend/internal/logquery"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/platform/wire"
)

// fakeBus records what is published and lets a test answer on a
// subscribed topic, as Hub would.
type fakeBus struct {
	mu   sync.Mutex
	subs map[string]core.MessageHandler
	sent chan published
}

type published struct {
	topic   string
	payload any
}

func newFakeBus() *fakeBus {
	return &fakeBus{subs: map[string]core.MessageHandler{}, sent: make(chan published, 100)}
}

func (b *fakeBus) Subscribe(_ context.Context, topic, _ string, h core.MessageHandler) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.subs[topic] = h
	return nil
}

func (b *fakeBus) Publish(_ context.Context, topic string, payload any) error {
	b.sent <- published{topic, payload}
	return nil
}

func (b *fakeBus) answer(t *testing.T, ev msg.LogGrepEvent) {
	t.Helper()
	data, err := wire.Encode(ev)
	if err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	h := b.subs[msg.TopicLogGrepEvents("req-1")]
	b.mu.Unlock()
	h(core.InboundMessage{Data: data})
}

// next returns the next publish.
func (b *fakeBus) next(t *testing.T) published {
	t.Helper()
	select {
	case p := <-b.sent:
		return p
	case <-time.After(2 * time.Second):
		t.Fatal("nothing published")
		return published{}
	}
}

type fakeStore struct {
	runners []string
	tasks   []domain.Task
	runs    map[string]domain.RunTask
	// The stored-log index: shards, staged entries, and the days of the last
	// read.
	shards         []logindex.Shard
	staged         [][]byte
	fromDay, toDay time.Time
}

func (s *fakeStore) LogIndex(_ context.Context, _ string, fromDay, toDay time.Time) ([]logindex.Shard, [][]byte, error) {
	s.fromDay, s.toDay = fromDay, toDay
	return s.shards, s.staged, nil
}

func (s *fakeStore) RunnerIDs(context.Context, string) ([]string, error) { return s.runners, nil }

func (s *fakeStore) Tasks(_ context.Context, _ string, ids []string) ([]domain.Task, error) {
	var out []domain.Task
	for _, t := range s.tasks {
		if slices.Contains(ids, t.ID) {
			out = append(out, t)
		}
	}
	return out, nil
}

func (s *fakeStore) RunTasks(_ context.Context, _ string, ids []string) (map[string]domain.RunTask, error) {
	out := map[string]domain.RunTask{}
	for _, id := range ids {
		if r, ok := s.runs[id]; ok {
			out[id] = r
		}
	}
	return out, nil
}

type fakeFleet struct {
	conns map[string][]domain.RunnerConnection
}

func (f fakeFleet) OnlineRunners(context.Context, string) ([]string, error) {
	var out []string
	for id, cs := range f.conns {
		if len(cs) > 0 {
			out = append(out, id)
		}
	}
	return out, nil
}

func (f fakeFleet) RunningServices(context.Context, string, string) (int, error) { return 0, nil }

func (f fakeFleet) ListForOrg(_ context.Context, _, runnerID string) ([]domain.RunnerConnection, error) {
	return f.conns[runnerID], nil
}

func conn(id string) domain.RunnerConnection {
	return domain.RunnerConnection{ID: id}
}

type emitted struct {
	event string
	data  any
}

// search runs SearchRunners in the background and collects what it emits.
type search struct {
	bus    *fakeBus
	clock  *timex.FakeClock
	mu     sync.Mutex
	events []emitted
	done   chan bool
	merger *Merger
}

// startSearch runs SearchRunners, and SearchIndex too when index is given
// (its Gate, Blobs and Index are used).
func startSearch(t *testing.T, store *fakeStore, fleet fakeFleet, req Request, maxHits int, index ...Deps) *search {
	t.Helper()
	s := &search{bus: newFakeBus(), clock: timex.NewFake(), done: make(chan bool, 1)}
	d := Deps{Publisher: s.bus, Bus: s.bus, Live: fleet, Fleet: fleet, Store: store, Clock: s.clock, Logger: slog.New(slog.DiscardHandler)}
	for _, ix := range index {
		d.Gate, d.Blobs, d.Index = ix.Gate, ix.Blobs, ix.Index
	}
	svc := New(d)
	svc.newID = func() string { return "req-1" }
	sources := []Source{svc.SearchRunners}
	if len(index) > 0 {
		sources = append(sources, svc.SearchIndex)
	}
	if req.Query.Terms() == nil {
		q, err := logquery.Parse("boom", false)
		if err != nil {
			t.Fatal(err)
		}
		req.Query = q
	}
	req.OrgID = "org-1"
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	s.merger = NewMerger(maxHits, cancel, func(event string, data any) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.events = append(s.events, emitted{event, data})
	})
	go func() { s.done <- Run(ctx, req, s.merger, sources...) }()
	return s
}

func (s *search) wait(t *testing.T) bool {
	t.Helper()
	select {
	case truncated := <-s.done:
		return truncated
	case <-time.After(2 * time.Second):
		t.Fatal("search did not end")
		return false
	}
}

// sources returns each runner's last source state.
func (s *search) sources() map[string]SourceEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]SourceEvent{}
	for _, e := range s.events {
		if ev, ok := e.data.(SourceEvent); ok {
			out[ev.RunnerID] = ev
		}
	}
	return out
}

func (s *search) hits() []Hit {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Hit
	for _, e := range s.events {
		if ev, ok := e.data.(HitsEvent); ok {
			out = append(out, ev.Hits...)
		}
	}
	return out
}

func hitOf(runID string, n int64) msg.LogGrepHit {
	return msg.LogGrepHit{ExecutionID: runID, Line: msg.LogLine{N: n, Text: "boom"}}
}

// commands collects the n LogGrepCmds published first.
func commands(t *testing.T, b *fakeBus, n int) map[string]msg.LogGrepCmd {
	t.Helper()
	out := map[string]msg.LogGrepCmd{}
	for range n {
		p := b.next(t)
		cmd, ok := p.payload.(msg.LogGrepCmd)
		if !ok || p.topic != msg.TopicLogGrep("org-1", cmd.RunnerID) {
			t.Fatalf("published %+v on %s", p.payload, p.topic)
		}
		out[cmd.ConnectionID] = cmd
	}
	return out
}

