package bloomshard

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/logindex"
	"github.com/runwisp/station-backend/internal/logindex/logindextest"
	"github.com/runwisp/station-backend/internal/logquery"
)

// The benchmark corpus: benchSmallRuns runs of 20-200 lines plus one
// ID-dense service log of LOGINDEX_BENCH_MB megabytes (default 64; set 1024
// for the 1 GB case), built from 200 message templates.
const (
	benchSmallRuns = 3000
	benchShardRuns = 1024 // runs per packed shard, as the indexer packs them
	benchAbsentIDs = 20   // absent UUIDs and order numbers, averaged
)

type benchRun struct {
	raw, arc []byte
	task     string
	large    bool
}

type benchCorpus struct {
	runs         []benchRun
	raw, gz      int64
	gzBytes      [2]int64 // small runs, large log
	absentUUIDs  []string
	absentOrders []string
	presentWord  string
	built        []logindex.Entry // sketches, built on first use
	shards       [][]byte
}

var (
	corpusOnce sync.Once
	corpus     benchCorpus
	builtOnce  sync.Once
)

func loadCorpus(b *testing.B) *benchCorpus {
	corpusOnce.Do(func() {
		largeMB := 64
		if v, err := strconv.Atoi(os.Getenv("LOGINDEX_BENCH_MB")); err == nil && v > 0 {
			largeMB = v
		}
		g := logindextest.NewLogGen(7)
		ts := time.Date(2026, 11, 25, 0, 0, 0, 0, time.UTC)
		// 60 tasks, each logging 8 of the templates.
		tasks := g.TaskTemplates(60)
		for range benchSmallRuns {
			task := g.Rng.IntN(len(tasks))
			var raw []byte
			raw, ts = g.SmallRun(tasks[task], ts)
			corpus.runs = append(corpus.runs, benchRun{raw: raw, task: fmt.Sprint("task", task)})
		}
		var large bytes.Buffer
		large.Grow(largeMB << 20)
		for large.Len() < largeMB<<20 {
			ts = ts.Add(time.Duration(g.Rng.IntN(50)) * time.Millisecond)
			g.Line(&large, ts, g.Templates, g.Rng.IntN(20) == 0)
		}
		corpus.runs = append(corpus.runs, benchRun{raw: large.Bytes(), task: "service", large: true})

		var wg sync.WaitGroup
		for i := range corpus.runs {
			wg.Go(func() { corpus.runs[i].arc = logindextest.Gzip(corpus.runs[i].raw, 4<<20) })
		}
		wg.Wait()
		for _, r := range corpus.runs {
			k := 0
			if r.large {
				k = 1
			}
			corpus.raw += int64(len(r.raw))
			corpus.gz += int64(len(r.arc))
			corpus.gzBytes[k] += int64(len(r.arc))
		}
		absent := logindextest.NewLogGen(99)
		for range benchAbsentIDs {
			corpus.absentUUIDs = append(corpus.absentUUIDs, absent.UUID())
			corpus.absentOrders = append(corpus.absentOrders, "9"+fmt.Sprintf("%09d", absent.Rng.IntN(1_000_000_000)))
		}
		corpus.presentWord = "reconciled"
	})
	return &corpus
}

func buildCorpus(b *testing.B, ix *Index, c *benchCorpus) []logindex.Entry {
	entries := make([]logindex.Entry, len(c.runs))
	for i, r := range c.runs {
		rd := bytes.NewReader(r.arc)
		_, blocks, err := logindex.ParseHeader(rd)
		if err != nil {
			b.Fatal(err)
		}
		sk, err := ix.Build(context.Background(), rd, blocks)
		if err != nil {
			b.Fatal(err)
		}
		entries[i] = logindex.Entry{
			RunID: fmt.Sprintf("%06d", i), TaskID: r.task, RunnerID: "runner",
			Started: int64(i), Ended: int64(i), Key: fmt.Sprint("run", i), Blocks: blocks, Sketch: sk,
		}
	}
	return entries
}

// BenchmarkBuild indexes the whole corpus once per iteration.
func BenchmarkBuild(b *testing.B) {
	c := loadCorpus(b)
	var ix Index
	var entries []logindex.Entry
	b.SetBytes(c.raw)
	b.ResetTimer()
	start := time.Now()
	n := 0
	for b.Loop() {
		entries = buildCorpus(b, &ix, c)
		n++
	}
	elapsed := time.Since(start)
	b.StopTimer()
	var sk [2]int64
	for i, e := range entries {
		k := 0
		if c.runs[i].large {
			k = 1
		}
		sk[k] += int64(len(e.Sketch))
	}
	b.ReportMetric(float64(elapsed.Milliseconds())/float64(n)/(float64(c.raw)/(1<<20)), "ms/rawMB")
	b.ReportMetric(100*float64(sk[0]+sk[1])/float64(c.gz), "index-%gzip")
	b.ReportMetric(100*float64(sk[0])/float64(c.gzBytes[0]), "small-%gzip")
	b.ReportMetric(100*float64(sk[1])/float64(c.gzBytes[1]), "large-%gzip")
	b.ReportMetric(float64(c.gz)/(1<<20), "gzipMB")
}

// BenchmarkCandidates searches every shard of the corpus for four queries
// per iteration and reports the share of runs each lets through.
func BenchmarkCandidates(b *testing.B) {
	c := loadCorpus(b)
	var ix Index
	builtOnce.Do(func() {
		c.built = buildCorpus(b, &ix, c)
		for i := 0; i < len(c.built); i += benchShardRuns {
			shard, err := ix.Pack(c.built[i:min(i+benchShardRuns, len(c.built))])
			if err != nil {
				b.Fatal(err)
			}
			c.shards = append(c.shards, shard)
		}
	})
	// Each class's pass share is averaged over its queries.
	classes := []struct {
		name string
		qs   []string
	}{
		{"uuid", c.absentUUIDs},
		{"order", c.absentOrders},
		{"word", []string{c.presentWord}},
		{"exc", []string{"*Exception"}},
	}
	runs := float64(len(c.runs))
	large := c.built[len(c.built)-1]
	pass := make([]float64, len(classes))
	largeBlocks := make([]float64, len(classes))
	b.ResetTimer()
	for b.Loop() {
		for i, cl := range classes {
			pass[i], largeBlocks[i] = 0, 0
			for _, q := range cl.qs {
				pq := mustParse(b, q)
				for _, shard := range c.shards {
					got, err := ix.Candidates(bytes.NewReader(shard), int64(len(shard)), pq, logindex.Filter{})
					if err != nil {
						b.Fatal(err)
					}
					pass[i] += float64(len(got)) / float64(len(cl.qs))
					for _, cand := range got {
						if cand.Entry.TaskID == "service" {
							largeBlocks[i] += float64(len(cand.Matched)) / float64(len(cl.qs))
						}
					}
				}
			}
		}
	}
	b.StopTimer()
	for i, cl := range classes {
		b.ReportMetric(100*pass[i]/runs, cl.name+"-pass-%")
		b.ReportMetric(100*largeBlocks[i]/float64(len(large.Blocks)), cl.name+"-largeblk-%")
		if len(cl.qs) == 1 {
			b.ReportMetric(100*float64(trueRuns(c, mustParse(b, cl.qs[0])))/runs, cl.name+"-true-%")
		}
	}
}

// trueRuns counts the runs that really hold a matching line.
func trueRuns(c *benchCorpus, q logquery.Query) int {
	n := 0
	for _, r := range c.runs {
		sc := logquery.NewLineScanner(bytes.NewReader(r.raw))
		for sc.Scan() {
			if q.Match(sc.Text()) {
				n++
				break
			}
		}
	}
	return n
}
