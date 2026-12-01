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

func TestSearchRunners_MergesAndReportsNotSearched(t *testing.T) {
	store := &fakeStore{
		runners: []string{"r1", "r2", "r3"},
		runs: map[string]domain.RunTask{
			"e1": {TaskID: "t1", TaskName: "backup", RunnerID: "r1"},
			"e3": {TaskID: "t3", TaskName: "deploy", RunnerID: "r2"},
		},
	}
	fleet := fakeFleet{conns: map[string][]domain.RunnerConnection{
		"r1": {conn("c1")},
		"r2": {conn("c2")},
	}}
	s := startSearch(t, store, fleet, Request{}, DefaultMaxHits)
	cmds := commands(t, s.bus, 2)
	if c := cmds["c1"]; c.MaxHits != DefaultMaxHits || c.Timeout != grepTimeout || c.TaskIDs != nil || c.TaskNames != nil || len(c.Terms) != 1 || c.Context != HitContext {
		t.Fatalf("command = %+v", c)
	}

	s.bus.answer(t, msg.LogGrepEvent{RunnerID: "r1", ConnectionID: "c1", Hits: []msg.LogGrepHit{hitOf("e1", 4)},
		Progress: msg.LogGrepProgress{RunsScanned: 1, RunsTotal: 2}})
	s.bus.answer(t, msg.LogGrepEvent{RunnerID: "r1", ConnectionID: "c1", Hits: []msg.LogGrepHit{hitOf("e1", 4), hitOf("e1", 9)}})
	s.bus.answer(t, msg.LogGrepEvent{RunnerID: "r1", ConnectionID: "c1", Done: true, Stopped: "done",
		Progress: msg.LogGrepProgress{RunsScanned: 2, RunsTotal: 2, BytesScanned: 10}})
	s.bus.answer(t, msg.LogGrepEvent{RunnerID: "r2", ConnectionID: "c2", Hits: []msg.LogGrepHit{hitOf("e3", 1)}, Done: true, Stopped: "done"})
	if truncated := s.wait(t); truncated {
		t.Fatal("truncated")
	}

	src := s.sources()
	for id, want := range map[string]SourceEvent{
		"r1": {State: StateDone, Progress: msg.LogGrepProgress{RunsScanned: 2, RunsTotal: 2, BytesScanned: 10}},
		"r2": {State: StateDone},
		"r3": {State: StateNotSearched, Reason: ReasonOffline},
	} {
		got := src[id]
		if got.State != want.State || got.Reason != want.Reason || got.Progress != want.Progress || got.Source != SourceRunner || got.Name != id {
			t.Errorf("%s: source = %+v, want %+v", id, got, want)
		}
	}
	hits := s.hits()
	if len(hits) != 3 {
		t.Fatalf("hits = %+v", hits)
	}
	if h := hits[0]; h.RunID != "e1" || h.TaskID != "t1" || h.TaskName != "backup" || h.RunnerID != "r1" || h.Before == nil || h.After == nil {
		t.Fatalf("hit = %+v", h)
	}
	if hits[1].Line.N != 9 || hits[2].RunID != "e3" {
		t.Fatalf("hits = %+v", hits)
	}
}

// At the cap the search stops: every runner still searching gets a cancel.
func TestSearchRunners_CapCancels(t *testing.T) {
	store := &fakeStore{runners: []string{"r1", "r2"}, runs: map[string]domain.RunTask{"e1": {TaskID: "t1", RunnerID: "r1"}}}
	fleet := fakeFleet{conns: map[string][]domain.RunnerConnection{"r1": {conn("c1")}, "r2": {conn("c2")}}}
	s := startSearch(t, store, fleet, Request{}, 2)
	commands(t, s.bus, 2)
	s.bus.answer(t, msg.LogGrepEvent{RunnerID: "r1", ConnectionID: "c1", Hits: []msg.LogGrepHit{hitOf("e1", 1), hitOf("e1", 2), hitOf("e1", 3)}})
	if !s.wait(t) {
		t.Fatal("not truncated")
	}
	if n := len(s.hits()); n != 2 || !s.merger.Full() {
		t.Fatalf("hits = %d, full = %v", n, s.merger.Full())
	}
	cancelled := map[string]bool{}
	for range 2 {
		p := s.bus.next(t)
		c, ok := p.payload.(msg.LogGrepCancel)
		if !ok || !c.Cancel || c.RequestID != "req-1" || p.topic != msg.TopicLogGrep("org-1", c.RunnerID) {
			t.Fatalf("published %+v on %s", p.payload, p.topic)
		}
		cancelled[c.RunnerID] = true
	}
	if !cancelled["r1"] || !cancelled["r2"] {
		t.Fatalf("cancelled %v", cancelled)
	}
}

// A runner that doesn't answer in time is reported timed out and cancelled.
func TestSearchRunners_Timeout(t *testing.T) {
	store := &fakeStore{runners: []string{"r1"}}
	fleet := fakeFleet{conns: map[string][]domain.RunnerConnection{"r1": {conn("c1")}}}
	s := startSearch(t, store, fleet, Request{}, DefaultMaxHits)
	commands(t, s.bus, 1)
	s.clock.Advance(orgSearchTimeout)
	if !s.wait(t) {
		t.Fatal("not truncated")
	}
	if src := s.sources()["r1"]; src.State != StateTimeout {
		t.Fatalf("source = %+v", src)
	}
	if c, ok := s.bus.next(t).payload.(msg.LogGrepCancel); !ok || c.RunnerID != "r1" {
		t.Fatalf("no cancel: %+v", c)
	}
}

// A caller limited to some tasks searches only their runners, sends the
// daemons their keys, and gets only their hits: not another task's, nor a
// deleted run's.
func TestSearchRunners_TaskScope(t *testing.T) {
	store := &fakeStore{
		runners: []string{"r1", "r2"},
		tasks: []domain.Task{
			{ID: "t1", RunnerID: "r1", Name: "backup", Sync: new("h")},
			{ID: "t2", RunnerID: "r1", Name: "other"},
			{ID: "t3", RunnerID: "r2", Name: "deploy"},
		},
		runs: map[string]domain.RunTask{
			"e1": {TaskID: "t1", RunnerID: "r1"},
			"e2": {TaskID: "t2", RunnerID: "r1"},
		},
	}
	fleet := fakeFleet{conns: map[string][]domain.RunnerConnection{"r1": {conn("c1")}, "r2": {conn("c2")}}}
	s := startSearch(t, store, fleet, Request{Tasks: []string{"t1"}}, DefaultMaxHits)
	cmds := commands(t, s.bus, 1)
	if c, ok := cmds["c1"]; !ok || !slices.Equal(c.TaskIDs, []string{"t1"}) || !slices.Equal(c.TaskNames, []string{"backup"}) {
		t.Fatalf("commands = %+v", cmds)
	}
	s.bus.answer(t, msg.LogGrepEvent{RunnerID: "r1", ConnectionID: "c1", Done: true,
		Hits: []msg.LogGrepHit{hitOf("e1", 1), hitOf("e2", 1), hitOf("e9", 1)}})
	s.wait(t)
	if hits := s.hits(); len(hits) != 1 || hits[0].RunID != "e1" {
		t.Fatalf("hits = %+v", hits)
	}
	if _, listed := s.sources()["r2"]; listed {
		t.Fatal("r2 is out of the caller's scope")
	}
}

// A daemon's failure is the runner's error state; its hits still count.
func TestSearchRunners_DaemonError(t *testing.T) {
	store := &fakeStore{runners: []string{"r1"}}
	fleet := fakeFleet{conns: map[string][]domain.RunnerConnection{"r1": {conn("c1")}}}
	s := startSearch(t, store, fleet, Request{}, DefaultMaxHits)
	commands(t, s.bus, 1)
	s.bus.answer(t, msg.LogGrepEvent{RunnerID: "r1", ConnectionID: "c1", Done: true, Err: "unsupported: nope"})
	s.wait(t)
	if src := s.sources()["r1"]; src.State != StateError || src.Reason != "unsupported: nope" {
		t.Fatalf("source = %+v", src)
	}
}

// The merger keeps the first copy of a line, whichever source sends it.
func TestMergerDedupesAcrossSources(t *testing.T) {
	var got []HitsEvent
	m := NewMerger(10, func() {}, func(_ string, data any) { got = append(got, data.(HitsEvent)) })
	m.Hits("index", "", []Hit{{RunID: "e1", Line: msg.LogLine{N: 4}}})
	m.Hits(SourceRunner, "r1", []Hit{{RunID: "e1", Line: msg.LogLine{N: 4}}, {RunID: "e1", Line: msg.LogLine{N: 5}}})
	m.Hits(SourceRunner, "r1", []Hit{{RunID: "e1", Line: msg.LogLine{N: 5}}})
	if len(got) != 2 || got[0].Source != "index" || len(got[1].Hits) != 1 || got[1].Hits[0].Line.N != 5 {
		t.Fatalf("emitted %+v", got)
	}
}
