//go:build scale

package logsearch

// The scale test: the stored-log search of one org at a million runs a month
// (about 33k a day). It writes one day of runs to disk (LOGINDEX_SCALE_RUNS
// short runs plus LOGINDEX_SCALE_SERVICES ID-dense service logs, together
// LOGINDEX_SCALE_MB megabytes, that ran all week), indexes it, files the same day under each of
// LOGINDEX_SCALE_DAYS days with fresh run ids, and searches 1, 7 and 30 days
// of it as the dashboard does, counting the bytes and requests each search
// makes of the blob store. It also measures indexing and the day merge.
//
//	go test -tags scale -run TestScale -v -timeout 60m ./internal/services/api/logsearch/
//
// LOGINDEX_SCALE_DIR keeps the files (default: a temp dir).

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/logindex"
	"github.com/runwisp/station-backend/internal/logindex/bloomshard"
	"github.com/runwisp/station-backend/internal/logindex/logindextest"
	"github.com/runwisp/station-backend/internal/logquery"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

const (
	scalePresentUUID = "1d1e2f30-4a5b-4c6d-8e7f-90a1b2c3d4e5"
	scaleRareWord    = "quixotic"
	dayMs            = int64(24 * time.Hour / time.Millisecond)
)

func envInt(name string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(name)); err == nil && v > 0 {
		return v
	}
	return def
}

// diskBlobs is a blob store over files that counts what is read, apart for
// index shards and archives.
type diskBlobs struct {
	dir                  string
	shardReqs, arcReqs   atomic.Int64
	shardBytes, arcBytes atomic.Int64
}

func (b *diskBlobs) path(key string) string { return filepath.Join(b.dir, key) }

func (b *diskBlobs) count(key string, reqs, n int64) {
	if strings.Contains(key, "/index/") {
		b.shardReqs.Add(reqs)
		b.shardBytes.Add(n)
	} else {
		b.arcReqs.Add(reqs)
		b.arcBytes.Add(n)
	}
}

func (b *diskBlobs) reset() {
	b.shardReqs.Store(0)
	b.arcReqs.Store(0)
	b.shardBytes.Store(0)
	b.arcBytes.Store(0)
}

func (b *diskBlobs) OpenKey(_ context.Context, key string) (io.ReadCloser, error) {
	f, err := os.Open(b.path(key))
	if err != nil {
		return nil, err
	}
	b.count(key, 1, 0)
	return struct {
		io.Reader
		io.Closer
	}{&countReader{r: f, n: func(n int) { b.count(key, 0, int64(n)) }}, f}, nil
}

func (b *diskBlobs) OpenRange(_ context.Context, key string, off, n int64) (io.ReadCloser, error) {
	f, err := os.Open(b.path(key))
	if err != nil {
		return nil, err
	}
	b.count(key, 1, n)
	return struct {
		io.Reader
		io.Closer
	}{io.NewSectionReader(f, off, n), f}, nil
}

type countReader struct {
	r io.Reader
	n func(int)
}

func (c *countReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n(n)
	return n, err
}

func (b *diskBlobs) write(t testing.TB, key string, data []byte) {
	t.Helper()
	p := b.path(key)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// scaleStore serves the shards and resolves every run to its task.
type scaleStore struct {
	shards []logindex.Shard
	taskOf []string // by run number
}

func (s *scaleStore) LogIndex(_ context.Context, _ string, fromDay, toDay time.Time) ([]logindex.Shard, [][]byte, error) {
	var out []logindex.Shard
	for _, sh := range s.shards {
		if !sh.Day.Before(fromDay) && !sh.Day.After(toDay) {
			out = append(out, sh)
		}
	}
	return out, nil, nil
}

func (s *scaleStore) RunnerIDs(context.Context, string) ([]string, error) { return nil, nil }

func (s *scaleStore) Tasks(context.Context, string, []string) ([]domain.Task, error) {
	return nil, nil
}

func (s *scaleStore) RunTasks(_ context.Context, _ string, ids []string) (map[string]domain.RunTask, error) {
	out := make(map[string]domain.RunTask, len(ids))
	for _, id := range ids {
		i, _ := strconv.Atoi(id[strings.IndexByte(id, '-')+1:])
		out[id] = domain.RunTask{TaskID: s.taskOf[i], TaskName: s.taskOf[i], RunnerID: "runner"}
	}
	return out, nil
}

// timedIndex adds up the time spent in Candidates (reading and probing
// sketches) and the candidate blocks it returns.
type timedIndex struct {
	logindex.Index
	probe, blocks atomic.Int64
}

func (x *timedIndex) Candidates(shard io.ReaderAt, size int64, q logquery.Query, f logindex.Filter) ([]logindex.Candidate, error) {
	start := time.Now()
	defer func() { x.probe.Add(int64(time.Since(start))) }()
	cs, err := x.Index.Candidates(shard, size, q, f)
	for _, c := range cs {
		x.blocks.Add(int64(len(c.Matched)))
	}
	return cs, err
}

// scaleDay is one day of runs, indexed.
type scaleDay struct {
	entries       []logindex.Entry // day 0's
	taskOf        []string
	raw, gz       [2]int64 // small runs, service logs
	sketch        [2]int64
	staged        int64 // bytes of the small runs' staged entries
	buildNs       [2]int64
	arcKeys       []string
	smallRuns     int
	serviceBlocks int
}

func buildScaleDay(t *testing.T, blobs *diskBlobs, ix logindex.Index, runs, services, serviceMB int, today time.Time) *scaleDay {
	g := logindextest.NewLogGen(7)
	tasks := g.TaskTemplates(200)
	d := &scaleDay{smallRuns: runs, taskOf: make([]string, runs+services)}
	d.entries = make([]logindex.Entry, runs+services)
	type job struct {
		i   int
		raw []byte
	}
	jobs := make(chan job, 64)
	var wg sync.WaitGroup
	var mu sync.Mutex
	build := func(i int, raw []byte, blockSize int) {
		arc := logindextest.Gzip(raw, blockSize)
		key := fmt.Sprintf("org-1/arc/%06d.log.gz", i)
		blobs.write(t, key, arc)
		start := time.Now()
		r := bytes.NewReader(arc)
		_, blocks, err := logindex.ParseHeader(r)
		if err != nil {
			t.Error(err)
			return
		}
		sk, err := ix.Build(context.Background(), r, blocks)
		if err != nil {
			t.Error(err)
			return
		}
		ns := time.Since(start).Nanoseconds()
		k := 0
		if i >= runs {
			k = 1
		}
		e := &d.entries[i]
		e.Key, e.Blocks, e.Sketch = key, blocks, sk
		var staged int
		if k == 0 {
			p, err := ix.Pack([]logindex.Entry{*e})
			if err != nil {
				t.Error(err)
			}
			staged = len(p)
		}
		mu.Lock()
		d.raw[k] += int64(len(raw))
		d.gz[k] += int64(len(arc))
		d.sketch[k] += int64(len(sk))
		d.buildNs[k] += ns
		d.staged += int64(staged)
		mu.Unlock()
	}
	for range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			for j := range jobs {
				build(j.i, j.raw, 4<<20)
			}
		})
	}
	ts := today.Add(-time.Hour)
	for i := range runs {
		task := g.Rng.IntN(len(tasks))
		raw, end := g.SmallRun(tasks[task], ts)
		switch i {
		case runs / 3, runs / 2, 2 * runs / 3:
			raw = fmt.Appendf(raw, "%s WARN  [auth] user %s flagged as %s\n", end.Format("2006-01-02T15:04:05.000Z"), scalePresentUUID, scaleRareWord)
		}
		d.taskOf[i] = fmt.Sprint("task", task)
		ended := today.UnixMilli() + int64(i)*dayMs/int64(runs)
		d.entries[i] = logindex.Entry{TaskID: d.taskOf[i], RunnerID: fmt.Sprint("runner-", task%5), Started: ended - int64(end.Sub(ts)/time.Millisecond), Ended: ended}
		jobs <- job{i, raw}
	}
	close(jobs)
	wg.Wait()

	// Each service log is its own text, so their blocks' false positives
	// don't repeat one another.
	var large bytes.Buffer
	for s := range services {
		size := serviceMB << 20 / services
		large.Reset()
		large.Grow(size)
		ts = today.AddDate(0, 0, -6)
		for large.Len() < size {
			ts = ts.Add(time.Duration(g.Rng.IntN(50)) * time.Millisecond)
			g.Line(&large, ts, g.Templates, g.Rng.IntN(20) == 0)
		}
		i := runs + s
		d.taskOf[i] = fmt.Sprint("service", s)
		d.entries[i] = logindex.Entry{TaskID: d.taskOf[i], RunnerID: "runner-0", Started: today.AddDate(0, 0, -6).UnixMilli(), Ended: today.UnixMilli() + dayMs - 1}
		build(i, large.Bytes(), 4<<20)
		d.serviceBlocks += len(d.entries[i].Blocks)
	}
	return d
}

// dayEntries are day 0's entries filed under the day d days earlier, with
// their own run ids.
func (d *scaleDay) dayEntries(day int) []logindex.Entry {
	out := slices.Clone(d.entries)
	for i := range out {
		out[i].RunID = fmt.Sprintf("d%02d-%06d", day, i)
		out[i].Started -= int64(day) * dayMs
		out[i].Ended -= int64(day) * dayMs
	}
	return out
}

// heapPeak samples the heap until stop is called and returns the peak over
// what was live at the start. The collector runs eagerly meanwhile, so the
// peak is near what was live rather than garbage.
func heapPeak() (stop func() int64) {
	gc := debug.SetGCPercent(5)
	runtime.GC()
	sample := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	read := func() int64 {
		metrics.Read(sample)
		return int64(sample[0].Value.Uint64())
	}
	base := read()
	var peak atomic.Int64
	done := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		tick := time.NewTicker(2 * time.Millisecond)
		defer tick.Stop()
		for {
			if v := read(); v > peak.Load() {
				peak.Store(v)
			}
			select {
			case <-done:
				return
			case <-tick.C:
			}
		}
	}()
	return func() int64 {
		close(done)
		<-finished
		debug.SetGCPercent(gc)
		return peak.Load() - base
	}
}

func mb(n int64) float64 { return float64(n) / (1 << 20) }

func TestScale(t *testing.T) {
	runs := envInt("LOGINDEX_SCALE_RUNS", 33_000)
	services := envInt("LOGINDEX_SCALE_SERVICES", 3)
	serviceMB := envInt("LOGINDEX_SCALE_MB", 3072)
	days := envInt("LOGINDEX_SCALE_DAYS", 30)
	dir := os.Getenv("LOGINDEX_SCALE_DIR")
	if dir == "" {
		dir = t.TempDir()
	}
	blobs := &diskBlobs{dir: dir}
	ix := &timedIndex{Index: &bloomshard.Index{}}
	today := time.Date(2026, 11, 25, 0, 0, 0, 0, time.UTC)

	start := time.Now()
	d := buildScaleDay(t, blobs, ix, runs, services, serviceMB, today)
	t.Logf("corpus: %d short runs (%.0f MB raw, %.1f MB gzip) + %d service logs (%.0f MB raw, %.1f MB gzip, %d blocks), built in %v",
		runs, mb(d.raw[0]), mb(d.gz[0]), services, mb(d.raw[1]), mb(d.gz[1]), d.serviceBlocks, time.Since(start).Round(time.Second))
	t.Logf("indexing: short runs %.2f ms/raw MB, sketch %.1f%% of gzip; service logs %.2f ms/raw MB, sketch %.1f%% of gzip; all %.1f%%",
		float64(d.buildNs[0])/1e6/mb(d.raw[0]), 100*float64(d.sketch[0])/float64(d.gz[0]),
		float64(d.buildNs[1])/1e6/mb(d.raw[1]), 100*float64(d.sketch[1])/float64(d.gz[1]),
		100*float64(d.sketch[0]+d.sketch[1])/float64(d.gz[0]+d.gz[1]))
	t.Logf("staged entry: %d B per short run on average", d.staged/int64(runs))

	// The day merge: day 0 packed as the indexer packs it, 1024 entries a
	// shard and each service log alone, then merged.
	entries := d.dayEntries(0)
	var parts []logindex.Shard
	for i := 0; i < runs; i += 1024 {
		parts = append(parts, writeShard(t, blobs, ix, today, fmt.Sprintf("part%03d", i/1024), entries[i:min(i+1024, runs)]))
	}
	for s := range services {
		parts = append(parts, writeShard(t, blobs, ix, today, fmt.Sprint("service", s), entries[runs+s:runs+s+1]))
	}
	entries = nil
	measureRewrite(t, blobs, ix, "day merge", parts, func(string) bool { return true })

	// The days, newest first.
	store := &scaleStore{taskOf: d.taskOf}
	var sketchBytes int64
	for day := range days {
		sh := writeShard(t, blobs, ix, today.AddDate(0, 0, -day), fmt.Sprintf("day%02d", day), d.dayEntries(day))
		store.shards = append(store.shards, sh)
		sketchBytes += sh.Bytes
	}
	t.Logf("shards: %d days, %.1f MB a day, %.0f MB in all", days, mb(store.shards[0].Bytes), mb(sketchBytes))
	// Retention: a day shard that lost a quarter of its runs is rewritten.
	measureRewrite(t, blobs, ix, "repack 75% live", store.shards[:1], func(id string) bool {
		i, _ := strconv.Atoi(id[strings.IndexByte(id, '-')+1:])
		return i%4 != 0
	})
	d.entries = nil
	runtime.GC()

	queries := []struct{ name, q string }{
		{"absent UUID", "5b3c2d1e-0f9a-4b8c-9d7e-6f5a4b3c2d1e"},
		{"absent order", "9123456789"},
		{"present UUID", scalePresentUUID},
		{"rare word", scaleRareWord},
		{"common word", "reconciled"},
		{"*Exception", "*Exception"},
		{"phrase", `"refund issued"`},
	}
	svc := New(Deps{Store: store, Blobs: blobs, Index: ix, Clock: timex.NewFakeAt(today.Add(23 * time.Hour)), Logger: slog.New(slog.DiscardHandler)})
	t.Logf("%-13s %4s %10s %7s %6s %7s %10s %6s %9s %9s %9s %5s %s", "query", "days", "sketchMB", "sketch%", "reqs", "blocks", "archiveMB", "reqs", "probe", "first", "done", "hits", "trunc")
	for _, q := range queries {
		pq, err := logquery.Parse(q.q, false)
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range []int{1, 7, 30} {
			if n > days {
				continue
			}
			var inRange int64
			for _, sh := range store.shards[:n] {
				inRange += sh.Bytes
			}
			blobs.reset()
			ix.probe.Store(0)
			ix.blocks.Store(0)
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			var first time.Duration
			hits := 0
			begin := time.Now()
			m := NewMerger(DefaultMaxHits, cancel, func(event string, data any) {
				if ev, ok := data.(HitsEvent); ok {
					if hits == 0 {
						first = time.Since(begin)
					}
					hits += len(ev.Hits)
				}
			})
			truncated := Run(ctx, Request{OrgID: "org-1", Query: pq, Since: today.AddDate(0, 0, 1-n).UnixMilli()}, m, svc.SearchIndex)
			total := time.Since(begin)
			cancel()
			t.Logf("%-13s %4d %10.1f %6.1f%% %6d %7d %10.1f %6d %9v %9v %9v %5d %v", q.name, n,
				mb(blobs.shardBytes.Load()), 100*float64(blobs.shardBytes.Load())/float64(inRange), blobs.shardReqs.Load(), ix.blocks.Load(),
				mb(blobs.arcBytes.Load()), blobs.arcReqs.Load(),
				time.Duration(ix.probe.Load()).Round(time.Millisecond), first.Round(time.Millisecond), total.Round(time.Millisecond), hits, truncated)
		}
	}
}

func writeShard(t *testing.T, blobs *diskBlobs, ix logindex.Index, day time.Time, id string, entries []logindex.Entry) logindex.Shard {
	t.Helper()
	data, err := ix.Pack(entries)
	if err != nil {
		t.Fatal(err)
	}
	key := "org-1/index/" + day.Format(time.DateOnly) + "/" + id + ".lx"
	blobs.write(t, key, data)
	return logindex.Shard{ID: id, Day: day, Key: key, Entries: len(entries), Bytes: int64(len(data))}
}

// measureRewrite rewrites shards into one without the runs keep refuses, as
// the indexer's merge and repack do, and logs its time and peak heap.
func measureRewrite(t *testing.T, blobs *diskBlobs, ix logindex.Index, name string, shards []logindex.Shard, keep func(string) bool) {
	t.Helper()
	var in int64
	for _, s := range shards {
		in += s.Bytes
	}
	stop := heapPeak()
	start := time.Now()
	out, kept := rewriteShards(t, blobs, ix, shards, keep)
	elapsed := time.Since(start)
	peak := stop()
	t.Logf("%s: %d shards, %.1f MB -> %.1f MB (%d entries) in %v, peak heap %.0f MB", name, len(shards), mb(in), mb(out), kept,
		elapsed.Round(time.Millisecond), mb(peak))
}

// rewriteShards is logindexer's rewrite without the database: merge the
// shards, keeping the live entries, streaming the result to a file.
func rewriteShards(t *testing.T, blobs *diskBlobs, ix logindex.Index, shards []logindex.Shard, keep func(string) bool) (int64, int) {
	t.Helper()
	srcs := make([]logindex.ShardSource, len(shards))
	for i, s := range shards {
		srcs[i] = logindex.Source(context.Background(), blobs, s)
	}
	m, err := ix.Merge(context.Background(), srcs, keep)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(blobs.path("org-1/index/merged.lx"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := m.Write(f); err != nil {
		t.Fatal(err)
	}
	return m.Size, m.Entries
}
