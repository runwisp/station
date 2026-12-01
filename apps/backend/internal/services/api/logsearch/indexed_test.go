package logsearch

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/logindex"
	"github.com/runwisp/station-backend/internal/logindex/bloomshard"
	"github.com/runwisp/station-backend/internal/logindex/logindextest"
	"github.com/runwisp/station-backend/internal/logquery"
	"github.com/runwisp/station-backend/internal/msg"
)

// memBlobs is a blob store in memory.
type memBlobs map[string][]byte

func (b memBlobs) OpenKey(_ context.Context, key string) (io.ReadCloser, error) {
	data, ok := b[key]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func (b memBlobs) OpenRange(_ context.Context, key string, off, n int64) (io.ReadCloser, error) {
	data, ok := b[key]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return io.NopCloser(io.NewSectionReader(bytes.NewReader(data), off, n)), nil
}

type gateFunc func(orgID string) bool

func (g gateFunc) Allowed(_ context.Context, orgID string) (bool, error) { return g(orgID), nil }

// archived stores a run's log as the daemon archives it, cut into blocks of
// about blockSize bytes (one block when 0), and returns its index entry.
func archived(t *testing.T, blobs memBlobs, runID, taskID string, started int64, lines []string, blockSize int) logindex.Entry {
	t.Helper()
	key := "org-1/2026-11/" + runID + ".log.gz"
	blobs[key] = logindextest.Gzip([]byte(strings.Join(lines, "\n")+"\n"), blockSize)
	r := bytes.NewReader(blobs[key])
	_, blocks, err := logindex.ParseHeader(r)
	if err != nil {
		t.Fatal(err)
	}
	sk, err := (&bloomshard.Index{}).Build(t.Context(), r, blocks)
	if err != nil {
		t.Fatal(err)
	}
	return logindex.Entry{RunID: runID, TaskID: taskID, RunnerID: "r1", Started: started, Ended: started + 1000, Key: key, Blocks: blocks, Sketch: sk}
}

// packed stores entries as one shard and returns its row.
func packed(t *testing.T, blobs memBlobs, id string, entries ...logindex.Entry) logindex.Shard {
	t.Helper()
	data, err := (&bloomshard.Index{}).Pack(entries)
	if err != nil {
		t.Fatal(err)
	}
	key := "org-1/index/2026-11-25/" + id + ".lx"
	blobs[key] = data
	return logindex.Shard{ID: id, Key: key, Entries: len(entries), Bytes: int64(len(data))}
}

// staged packs one entry as the one-entry shard staged in Postgres.
func staged(t *testing.T, e logindex.Entry) []byte {
	t.Helper()
	data, err := (&bloomshard.Index{}).Pack([]logindex.Entry{e})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func parse(t *testing.T, q string) logquery.Query {
	t.Helper()
	pq, err := logquery.Parse(q, false)
	if err != nil {
		t.Fatal(err)
	}
	return pq
}

// searchIndex runs the index source alone (the store lists no runner).
func searchIndex(t *testing.T, store *fakeStore, blobs memBlobs, req Request, maxHits int) (*search, bool) {
	t.Helper()
	s := startSearch(t, store, fakeFleet{}, req, maxHits, Deps{Blobs: blobs, Index: &bloomshard.Index{}})
	return s, s.wait(t)
}

func runTask(task string) domain.RunTask {
	return domain.RunTask{TaskID: task, TaskName: "name of " + task, RunnerID: "r1"}
}

func numbered(n int, line func(i int) string) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = line(i)
	}
	return out
}

func lineNs(lines []msg.LogLine) []int64 {
	var out []int64
	for _, l := range lines {
		out = append(out, l.N)
	}
	return out
}

// A refused org gets the index source's unavailable state, and the runners
// are still searched.
func TestSearchIndex_RefusedGateLeavesRunners(t *testing.T) {
	blobs := memBlobs{}
	e := archived(t, blobs, "e2", "t1", 1, []string{"boom"}, 0)
	store := &fakeStore{
		runners: []string{"r1"},
		runs:    map[string]domain.RunTask{"e1": runTask("t1"), "e2": runTask("t1")},
		shards:  []logindex.Shard{packed(t, blobs, "s1", e)},
	}
	fleet := fakeFleet{conns: map[string][]domain.RunnerConnection{"r1": {conn("c1")}}}
	s := startSearch(t, store, fleet, Request{}, DefaultMaxHits, Deps{Gate: gateFunc(func(string) bool { return false }), Blobs: blobs, Index: &bloomshard.Index{}})
	commands(t, s.bus, 1)
	s.bus.answer(t, msg.LogGrepEvent{RunnerID: "r1", ConnectionID: "c1", Hits: []msg.LogGrepHit{hitOf("e1", 3)}, Done: true, Stopped: "done"})
	s.wait(t)

	src := s.sources()
	if ix := src[""]; ix.Source != SourceIndex || ix.State != StateUnavailable || ix.Code != CodeLogIndexNotEnabled {
		t.Fatalf("index source = %+v, want unavailable with %s", ix, CodeLogIndexNotEnabled)
	}
	if r := src["r1"]; r.State != StateDone {
		t.Fatalf("runner source = %+v, want done", r)
	}
	if hits := s.hits(); len(hits) != 1 || hits[0].RunID != "e1" {
		t.Fatalf("hits = %+v, want the runner's only", hits)
	}
}

// A verified hit carries its run's labels, its stream and text as the
// daemons send them, two lines of context each side, and the line number
// the daemon gives the same line: its index in the log, also in a later
// block of the archive.
func TestSearchIndex_VerifiedHit(t *testing.T) {
	blobs := memBlobs{}
	short := archived(t, blobs, "e1", "t1", 2000, []string{
		"starting", "loading config", "\x1b[33mwarming up\x1b[0m", "[ERR] boom: disk full", "retrying", "giving up", "bye",
	}, 0)
	long := numbered(60, func(i int) string {
		if i == 47 {
			return "line 47 boom"
		}
		return fmt.Sprintf("line %02d filler", i)
	})
	multi := archived(t, blobs, "e2", "t1", 1000, long, 64)
	if len(multi.Blocks) < 5 {
		t.Fatalf("archive has %d blocks, want several", len(multi.Blocks))
	}
	store := &fakeStore{
		runs:   map[string]domain.RunTask{"e1": runTask("t1"), "e2": runTask("t1")},
		shards: []logindex.Shard{packed(t, blobs, "s1", multi)},
		// e1 is still staged; e2 too, as a pack between the two reads leaves it.
		staged: [][]byte{staged(t, short), staged(t, multi)},
	}
	s, truncated := searchIndex(t, store, blobs, Request{Query: parse(t, "boom"), Since: 500}, DefaultMaxHits)
	if truncated {
		t.Fatal("truncated")
	}
	if !store.fromDay.Equal(time.Unix(0, 0).UTC()) || !store.toDay.Equal(time.Unix(0, 0).UTC().AddDate(0, 0, 1)) {
		t.Fatalf("index read days %v..%v, want the start's day through tomorrow", store.fromDay, store.toDay)
	}
	hits := s.hits()
	if len(hits) != 2 {
		t.Fatalf("hits = %+v, want one per run", hits)
	}
	h := hits[0] // the newest run first
	if h.RunID != "e1" || h.TaskID != "t1" || h.TaskName != "name of t1" || h.RunnerID != "r1" {
		t.Fatalf("hit labels = %+v", h)
	}
	if h.Line != (msg.LogLine{N: 3, Stream: "stderr", Text: "boom: disk full"}) {
		t.Fatalf("hit line = %+v", h.Line)
	}
	if !slices.Equal(lineNs(h.Before), []int64{1, 2}) || !slices.Equal(lineNs(h.After), []int64{4, 5}) || h.Before[1].Text != "\x1b[33mwarming up\x1b[0m" {
		t.Fatalf("context = %+v / %+v", h.Before, h.After)
	}
	if h := hits[1]; h.RunID != "e2" || h.Line.N != 47 || h.Line.Text != long[47] {
		t.Fatalf("multi-block hit = %+v, want line 47", h)
	}
	if ix := s.sources()[""]; ix.State != StateDone || ix.Progress.RunsTotal != 2 || ix.Progress.RunsScanned != 2 {
		t.Fatalf("index source = %+v, want done after 2 runs", ix)
	}
}

// A block the index lets through (every word of the query is in it) whose
// lines don't match yields nothing.
func TestSearchIndex_DropsFalsePositive(t *testing.T) {
	blobs := memBlobs{}
	e := archived(t, blobs, "e1", "t1", 1, []string{"alpha one", "beta two"}, 0)
	store := &fakeStore{runs: map[string]domain.RunTask{"e1": runTask("t1")}, staged: [][]byte{staged(t, e)}}
	s, _ := searchIndex(t, store, blobs, Request{Query: parse(t, "alpha beta")}, DefaultMaxHits)
	if hits := s.hits(); len(hits) != 0 {
		t.Fatalf("hits = %+v, want none", hits)
	}
	if ix := s.sources()[""]; ix.Progress.RunsTotal != 1 || ix.Progress.BytesScanned == 0 {
		t.Fatalf("index source = %+v, want the candidate read", ix)
	}
}

// A run deleted since it was indexed is dropped, and so is a run of a task
// the caller may not read, by the index entry or by its row.
func TestSearchIndex_DropsDeletedAndForbiddenRuns(t *testing.T) {
	blobs := memBlobs{}
	e1 := archived(t, blobs, "e1", "t1", 1, []string{"boom"}, 0)
	gone := archived(t, blobs, "e2", "t1", 2, []string{"boom"}, 0)
	other := archived(t, blobs, "e3", "t2", 3, []string{"boom"}, 0)
	moved := archived(t, blobs, "e4", "t1", 4, []string{"boom"}, 0) // its row says t2
	store := &fakeStore{
		runs:   map[string]domain.RunTask{"e1": runTask("t1"), "e3": runTask("t2"), "e4": runTask("t2")},
		shards: []logindex.Shard{packed(t, blobs, "s1", e1, gone, other, moved)},
	}
	s, _ := searchIndex(t, store, blobs, Request{Query: parse(t, "boom"), Tasks: []string{"t1"}}, DefaultMaxHits)
	if hits := s.hits(); len(hits) != 1 || hits[0].RunID != "e1" {
		t.Fatalf("hits = %+v, want e1's only", hits)
	}

	// Without a task scope the deleted run is still dropped.
	s, _ = searchIndex(t, store, blobs, Request{Query: parse(t, "boom")}, DefaultMaxHits)
	var got []string
	for _, h := range s.hits() {
		got = append(got, h.RunID)
	}
	if !slices.Equal(got, []string{"e4", "e3", "e1"}) {
		t.Fatalf("hits of %v, want e4, e3, e1", got)
	}
}

// The search stops at the merger's cap, and after maxVerifyBlocks blocks,
// newest run first; either way it is truncated.
func TestSearchIndex_Caps(t *testing.T) {
	blobs := memBlobs{}
	older := archived(t, blobs, "e1", "t1", 1, []string{"boom 1"}, 0)
	newer := archived(t, blobs, "e2", "t1", 2, numbered(5, func(i int) string { return fmt.Sprintf("boom %d", i) }), 0)
	store := &fakeStore{
		runs:   map[string]domain.RunTask{"e1": runTask("t1"), "e2": runTask("t1")},
		shards: []logindex.Shard{packed(t, blobs, "s1", older, newer)},
	}
	s, truncated := searchIndex(t, store, blobs, Request{Query: parse(t, "boom")}, 3)
	if hits := s.hits(); !truncated || len(hits) != 3 || !s.merger.Full() || hits[0].RunID != "e2" {
		t.Fatalf("truncated %v, hits %+v; want 3 of e2's", truncated, hits)
	}

	old := maxVerifyBlocks
	maxVerifyBlocks = 1
	t.Cleanup(func() { maxVerifyBlocks = old })
	s, truncated = searchIndex(t, store, blobs, Request{Query: parse(t, "boom")}, DefaultMaxHits)
	if hits := s.hits(); !truncated || len(hits) != 5 || hits[4].RunID != "e2" {
		t.Fatalf("truncated %v, hits %+v; want e2's 5 only", truncated, hits)
	}
}

// readCounter counts the ranged reads of each blob.
type readCounter struct {
	memBlobs
	reads map[string]int
}

func (b *readCounter) OpenRange(ctx context.Context, key string, off, n int64) (io.ReadCloser, error) {
	b.reads[key]++
	return b.memBlobs.OpenRange(ctx, key, off, n)
}

// The search goes a day at a time, newest first, and stops once it has
// enough: an older day's shard is not read at all.
func TestSearchIndex_NewestDayFirst(t *testing.T) {
	blobs := &readCounter{memBlobs: memBlobs{}, reads: map[string]int{}}
	yesterday, today := time.Unix(0, 0).UTC(), time.Unix(0, 0).UTC().AddDate(0, 0, 1)
	old := archived(t, blobs.memBlobs, "e1", "t1", 1000, []string{"boom old"}, 0)
	recent := archived(t, blobs.memBlobs, "e2", "t1", today.UnixMilli(), numbered(3, func(i int) string { return fmt.Sprintf("boom %d", i) }), 0)
	s1, s2 := packed(t, blobs.memBlobs, "s1", old), packed(t, blobs.memBlobs, "s2", recent)
	s1.Day, s2.Day = yesterday, today
	store := &fakeStore{runs: map[string]domain.RunTask{"e1": runTask("t1"), "e2": runTask("t1")}, shards: []logindex.Shard{s1, s2}}

	s := startSearch(t, store, fakeFleet{}, Request{Query: parse(t, "boom")}, 3, Deps{Blobs: blobs, Index: &bloomshard.Index{}})
	if truncated := s.wait(t); !truncated {
		t.Fatal("not truncated")
	}
	if hits := s.hits(); len(hits) != 3 || hits[0].RunID != "e2" {
		t.Fatalf("hits = %+v, want e2's 3", hits)
	}
	if blobs.reads[s1.Key] != 0 || blobs.reads[s2.Key] == 0 {
		t.Fatalf("reads = %v, want today's shard only", blobs.reads)
	}

	// Without a cap it goes on to the older day.
	s = startSearch(t, store, fakeFleet{}, Request{Query: parse(t, "boom")}, DefaultMaxHits, Deps{Blobs: blobs, Index: &bloomshard.Index{}})
	s.wait(t)
	if hits := s.hits(); len(hits) != 4 || hits[3].RunID != "e1" {
		t.Fatalf("hits = %+v, want e2's then e1's", hits)
	}
	if d := s.sources()[""].Days; d == nil || *d != (DayProgress{Scanned: 2, Total: 2}) {
		t.Fatalf("days = %+v, want 2 of 2", d)
	}
}

// A run that started before the range but ran into it, like a long service,
// is searched; one that ended before the range is not.
func TestSearchIndexKeepsRunsOverlappingTheRange(t *testing.T) {
	blobs := memBlobs{}
	lines := []string{"boom"}
	into := archived(t, blobs, "into", "t1", 1000, lines, 64)    // ends at 2000
	before := archived(t, blobs, "before", "t1", 100, lines, 64) // ends at 1100
	store := &fakeStore{
		runs:   map[string]domain.RunTask{"into": runTask("t1"), "before": runTask("t1")},
		staged: [][]byte{staged(t, into), staged(t, before)},
	}
	s, _ := searchIndex(t, store, blobs, Request{Query: parse(t, "boom"), Since: 1500}, DefaultMaxHits)
	hits := s.hits()
	if len(hits) != 1 || hits[0].RunID != "into" {
		t.Fatalf("hits = %+v, want only the run that overlaps the range", hits)
	}
}

// A hit line cut at the 4 KiB limit is marked truncated, not continued: the
// continued flag is only for a segment of a line the daemon split.
func TestHitLine_CutIsTruncatedNotContinued(t *testing.T) {
	long := strings.Repeat("a", maxHitLineBytes+10)
	line := hitLine(3, "[ERR] "+long)
	if !line.Truncated || line.Continued || len(line.Text) != maxHitLineBytes || line.Stream != "stderr" {
		t.Fatalf("line = %+v", line)
	}
	if short := hitLine(4, "ok"); short.Truncated || short.Continued {
		t.Fatalf("short line = %+v", short)
	}
}
