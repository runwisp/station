package bloomshard

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"

	"github.com/runwisp/station-backend/internal/logindex"
	"github.com/runwisp/station-backend/internal/logindex/logindextest"
	"github.com/runwisp/station-backend/internal/logquery"
)

// build indexes raw as the daemon would archive it (blockSize 0: no table).
func build(t testing.TB, ix *Index, raw []byte, blockSize int) ([]byte, []logindex.Block, logindex.Sketch) {
	t.Helper()
	arc := logindextest.Gzip(raw, blockSize)
	r := bytes.NewReader(arc)
	_, blocks, err := logindex.ParseHeader(r)
	if err != nil {
		t.Fatal(err)
	}
	sk, err := ix.Build(context.Background(), r, blocks)
	if err != nil {
		t.Fatal(err)
	}
	return arc, blocks, sk
}

func mustParse(t testing.TB, q string) logquery.Query {
	t.Helper()
	pq, err := logquery.Parse(q, false)
	if err != nil {
		t.Fatalf("Parse(%q): %v", q, err)
	}
	return pq
}

// blockLines reads one block back as verify would, returning its lines.
func blockLines(t *testing.T, arc []byte, b logindex.Block) []string {
	t.Helper()
	n := b.CompLen
	if !b.Seekable {
		n = int64(len(arc)) - b.Offset
	}
	sc := logquery.NewLineScanner(logindex.OpenBlock(io.NewSectionReader(bytes.NewReader(arc), b.Offset, n), b))
	var lines []string
	for sc.Scan() {
		lines = append(lines, sc.Text())
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return lines
}

func TestRoundTrip(t *testing.T) {
	var ix Index
	var big bytes.Buffer
	for i := range 3000 {
		fmt.Fprintf(&big, "2026-11-25 INFO worker step %d order %010d\n", i, 1000000000+i)
	}
	big.WriteString("ERROR java.lang.IllegalStateException: ledger 3f2b9c1e-77aa-4c1d-9e0f-0123456789ab broken\n")
	for i := range 500 {
		fmt.Fprintf(&big, "2026-11-25 INFO worker tail %d\n", i)
	}
	bigRaw := big.Bytes()
	bigArc, bigBlocks, bigSketch := build(t, &ix, bigRaw, 8<<10)
	plainRaw := []byte("starting\nPHP Fatal error: Uncaught App\\Exceptions\\PaymentException: declined\ndone")
	plainArc, plainBlocks, plainSketch := build(t, &ix, plainRaw, 0)
	_, smallBlocks, smallSketch := build(t, &ix, []byte("hello world\nnothing to see\n"), 4<<20)

	if len(bigBlocks) < 5 {
		t.Fatalf("big log has %d blocks, want several", len(bigBlocks))
	}
	// FirstLine counts the lines before each block.
	var lines int64
	for i, b := range bigBlocks {
		if b.FirstLine != lines {
			t.Fatalf("block %d FirstLine = %d, want %d", i, b.FirstLine, lines)
		}
		lines += int64(len(blockLines(t, bigArc, b)))
	}

	entries := []logindex.Entry{
		{RunID: "01A", TaskID: "t2", RunnerID: "r1", Started: 100, Ended: 900, Key: "big.gz", Blocks: bigBlocks, Sketch: bigSketch},
		{RunID: "01B", TaskID: "t1", RunnerID: "r2", Started: 200, Ended: 300, Key: "plain.gz", Blocks: plainBlocks, Sketch: plainSketch},
		{RunID: "01C", TaskID: "t1", RunnerID: "r1", Started: 400, Ended: 500, Key: "small.gz", Blocks: smallBlocks, Sketch: smallSketch},
	}
	shard, err := ix.Pack(entries)
	if err != nil {
		t.Fatal(err)
	}
	candidates := func(q string, f logindex.Filter) []logindex.Candidate {
		t.Helper()
		got, err := ix.Candidates(bytes.NewReader(shard), int64(len(shard)), mustParse(t, q), f)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	got := candidates("3f2b9c1e-77aa-4c1d-9e0f-0123456789ab", logindex.Filter{})
	if len(got) != 1 || got[0].Entry.RunID != "01A" || len(got[0].Matched) != 1 {
		t.Fatalf("UUID candidates = %+v, want one block of 01A", got)
	}
	// The candidate block holds the line, at the number the log has it at.
	blk := got[0].Entry.Blocks[got[0].Matched[0]]
	hit := int64(-1)
	for i, line := range blockLines(t, bigArc, blk) {
		if strings.Contains(line, "3f2b9c1e") {
			hit = blk.FirstLine + int64(i)
		}
	}
	if hit != 3000 {
		t.Fatalf("hit at line %d, want 3000", hit)
	}

	if got := candidates("*Exception", logindex.Filter{}); len(got) != 2 || got[0].Entry.RunID != "01B" || got[1].Entry.RunID != "01A" {
		t.Fatalf("*Exception candidates = %+v, want 01B then 01A", got)
	}
	if got := candidates("*Exception", logindex.Filter{TaskIDs: []string{"t1"}}); len(got) != 1 || got[0].Entry.RunID != "01B" {
		t.Fatalf("task filter candidates = %+v, want 01B", got)
	}
	if got := candidates("*Exception", logindex.Filter{From: 350}); len(got) != 1 || got[0].Entry.RunID != "01A" {
		t.Fatalf("time filter candidates = %+v, want 01A", got)
	}
	if got := candidates("hello", logindex.Filter{RunnerIDs: []string{"r1"}}); len(got) != 1 || got[0].Entry.RunID != "01C" {
		t.Fatalf("runner filter candidates = %+v, want 01C", got)
	}
	if got := candidates("aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee", logindex.Filter{}); len(got) != 0 {
		t.Fatalf("absent UUID candidates = %+v, want none", got)
	}
	if got := candidates("declined", logindex.Filter{}); len(got) != 1 || got[0].Entry.Key != "plain.gz" ||
		!reflect.DeepEqual(got[0].Entry.Blocks, plainBlocks) || got[0].Entry.Sketch != nil {
		t.Fatalf("declined candidates = %+v, want plain.gz with its blocks and no sketch", got)
	}
	if lines := blockLines(t, plainArc, plainBlocks[0]); len(lines) != 3 {
		t.Fatalf("plain archive reads back %d lines, want 3", len(lines))
	}

	// A one-entry shard (a staged entry) probes the same way.
	want := 0
	for want+1 < len(bigBlocks) && bigBlocks[want+1].FirstLine <= 2999 {
		want++
	}
	if blocks := probeSketch(t, &ix, bigBlocks, bigSketch, "order 1000002999"); !containsInt(blocks, want) || len(blocks) > 3 {
		t.Fatalf("probe = %v; want block %d and few others", blocks, want)
	}
	if _, err := ix.Pack([]logindex.Entry{{RunID: "x", Sketch: logindex.Sketch{9, 9}}}); err == nil {
		t.Fatal("Pack of a corrupt sketch: want an error")
	}
	if _, err := ix.Candidates(bytes.NewReader(shard[:len(shard)-1]), int64(len(shard)-1), mustParse(t, "order"), logindex.Filter{}); err == nil {
		t.Fatal("Candidates of a cut shard: want an error")
	}
}

// probeSketch packs one sketch as a one-entry shard and returns the blocks
// Candidates lets through for q.
func probeSketch(t testing.TB, ix *Index, blocks []logindex.Block, sk logindex.Sketch, q string) []int {
	t.Helper()
	shard, err := ix.Pack([]logindex.Entry{{RunID: "r", TaskID: "t", Blocks: blocks, Sketch: sk}})
	if err != nil {
		t.Fatal(err)
	}
	return shardBlocks(t, ix, shard, "r", mustParse(t, q))
}

// shardBlocks returns the blocks of run Candidates lets through for q.
func shardBlocks(t testing.TB, ix *Index, shard []byte, run string, q logquery.Query) []int {
	t.Helper()
	got, err := ix.Candidates(bytes.NewReader(shard), int64(len(shard)), q, logindex.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range got {
		if c.Entry.RunID == run {
			return c.Matched
		}
	}
	return nil
}

// merge merges shards with Merge and returns the shard it writes.
func merge(t testing.TB, ix *Index, keep func(string) bool, shards ...[]byte) ([]byte, int) {
	t.Helper()
	srcs := make([]logindex.ShardSource, len(shards))
	for i, s := range shards {
		srcs[i] = logindex.ShardSource{R: bytes.NewReader(s), Size: int64(len(s))}
	}
	m, err := ix.Merge(context.Background(), srcs, keep)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := m.Write(&buf); err != nil {
		t.Fatal(err)
	}
	if int64(buf.Len()) != m.Size {
		t.Fatalf("Merge wrote %d bytes, planned %d", buf.Len(), m.Size)
	}
	return buf.Bytes(), m.Entries
}

// Merge interleaves the entries of its shards by task, drops those keep
// refuses, and keeps what the rest match; merging a merged shard again
// changes nothing.
func TestMergeDropsEntries(t *testing.T) {
	var ix Index
	var shards [][]byte
	for i := range 3 {
		var entries []logindex.Entry
		for j := range 3 {
			n := i*3 + j
			raw := fmt.Appendf(nil, "run %d says hello\nticket %d\n", n, 7000+n)
			if n == 4 {
				for k := range 4000 {
					raw = fmt.Appendf(raw, "long run line %d order %d\n", k, 1_000_000+k)
				}
			}
			_, blocks, sk := build(t, &ix, raw, 16<<10)
			entries = append(entries, logindex.Entry{RunID: fmt.Sprintf("run%d", n), TaskID: fmt.Sprint("t", n%2), Blocks: blocks, Sketch: sk, Ended: int64(n), Key: fmt.Sprint("k", n)})
		}
		shard, err := ix.Pack(entries)
		if err != nil {
			t.Fatal(err)
		}
		shards = append(shards, shard)
	}
	keep := func(run string) bool { return run != "run1" && run != "run6" }
	out, kept := merge(t, &ix, keep, shards...)
	if kept != 7 {
		t.Fatalf("Merge kept %d, want 7", kept)
	}
	ids := func(shard []byte, q string, f logindex.Filter) []string {
		t.Helper()
		cands, err := ix.Candidates(bytes.NewReader(shard), int64(len(shard)), mustParse(t, q), f)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, c := range cands {
			got = append(got, c.Entry.RunID)
		}
		return got
	}
	if got := ids(out, "hello", logindex.Filter{}); !reflect.DeepEqual(got, []string{"run8", "run7", "run5", "run4", "run3", "run2", "run0"}) {
		t.Fatalf("hello after Merge = %v", got)
	}
	if got := ids(out, "hello", logindex.Filter{TaskIDs: []string{"t1"}}); !reflect.DeepEqual(got, []string{"run7", "run5", "run3"}) {
		t.Fatalf("hello in t1 after Merge = %v", got)
	}
	if got := ids(out, "7004", logindex.Filter{}); !reflect.DeepEqual(got, []string{"run4"}) {
		t.Fatalf("7004 after Merge = %v", got)
	}
	if got := shardBlocks(t, &ix, out, "run4", mustParse(t, "1003999")); len(got) == 0 || len(got) > 2 {
		t.Fatalf("blocks of run4 for its last order = %v, want the last", got)
	}
	again, _ := merge(t, &ix, func(string) bool { return true }, out)
	if !bytes.Equal(again, out) {
		t.Fatal("merging a merged shard alone changed it")
	}
	if _, n := merge(t, &ix, func(string) bool { return false }, out); n != 0 {
		t.Fatalf("Merge keeping none kept %d", n)
	}
}

// TestNoFalseNegatives checks that any block holding a line a query matches
// passes the sketch, over random logs and queries built from their words.
func TestNoFalseNegatives(t *testing.T) {
	var ix Index
	rng := rand.New(rand.NewPCG(1, 2))
	// İ and the Kelvin sign fold to ASCII; the \xff separator is invalid UTF-8.
	alphabet := []rune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789éÉßΣσςЖжİı\u212a日本")
	seps := []string{" ", " ", "_", "-", ".", "/", ":", "=", "[", "] ", ", ", "\t", "\xff"}
	word := func() string {
		rs := make([]rune, 1+rng.IntN(9))
		for i := range rs {
			rs[i] = alphabet[rng.IntN(len(alphabet))]
		}
		return string(rs)
	}
	checked, coarse := 0, 0
	var prev []byte
	for round := range 40 {
		// Every fourth log has so many words that its segments go over their
		// cap and code words coarser, which the words' trigrams then narrow.
		vocab := make([]string, 50+rng.IntN(400))
		if round%4 == 3 {
			vocab = make([]string, 4000+rng.IntN(4000))
		}
		for i := range vocab {
			vocab[i] = word()
		}
		var raw strings.Builder
		var lines []string
		for range 200 + rng.IntN(1500) {
			var line strings.Builder
			for j := range 1 + rng.IntN(12) {
				if j > 0 {
					line.WriteString(seps[rng.IntN(len(seps))])
				}
				line.WriteString(vocab[rng.IntN(len(vocab))])
			}
			lines = append(lines, line.String())
			raw.WriteString(line.String() + "\n")
		}
		blockSize := []int{0, 2 << 10, 16 << 10}[round%3]
		arc, blocks, sk := build(t, &ix, []byte(raw.String()), blockSize)
		segs, err := parseSketch(sk)
		if err != nil {
			t.Fatal(err)
		}
		for _, sg := range segs {
			if sg.b[layerWord] < maxWordB {
				coarse++
			}
		}
		// The run is probed in a shard merged with the previous round's, as
		// a day merge leaves it: through the directory and the rows.
		run := fmt.Sprint("run", round)
		shard, err := ix.Pack([]logindex.Entry{{RunID: run, TaskID: fmt.Sprint("t", round%2), Blocks: blocks, Sketch: sk}})
		if err != nil {
			t.Fatal(err)
		}
		if prev != nil {
			shard, _ = merge(t, &ix, func(string) bool { return true }, prev, shard)
		}
		prev = shard
		blockText := make([][]string, len(blocks))
		for i, b := range blocks {
			blockText[i] = blockLines(t, arc, b)
		}

		for range 300 {
			src := lines[rng.IntN(len(lines))]
			q := randomQuery(rng, src)
			cs := rng.IntN(4) == 0
			pq, err := logquery.Parse(q, cs)
			if err != nil {
				continue
			}
			passed := shardBlocks(t, &ix, shard, run, pq)
			for i, text := range blockText {
				for _, line := range text {
					if pq.Match(line) {
						checked++
						if !containsInt(passed, i) {
							t.Fatalf("query %q (cs=%v) matches %q in block %d, which the sketch rejects", q, cs, line, i)
						}
						break
					}
				}
			}
		}
	}
	if checked < 1000 {
		t.Fatalf("only %d matching blocks checked; the queries are too strict", checked)
	}
	if coarse == 0 {
		t.Fatal("no segment went over its cap; the coarse word path went untested")
	}
}

// randomQuery cuts a query out of line: a substring, maybe several terms,
// with * on either side, escaped or quoted, and its case shuffled.
func randomQuery(rng *rand.Rand, line string) string {
	rs := []rune(line)
	var terms []string
	for range 1 + rng.IntN(3) {
		a := rng.IntN(len(rs))
		b := min(len(rs), a+1+rng.IntN(16))
		s := string(rs[a:b])
		if rng.IntN(3) == 0 {
			// Wildcard out a middle piece.
			m := []rune(s)
			if len(m) > 2 {
				i := 1 + rng.IntN(len(m)-1)
				j := min(len(m), i+rng.IntN(4))
				s = string(m[:i]) + "*" + string(m[j:])
			}
		}
		s = strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s)
		if strings.ContainsAny(s, " \t") {
			s = `"` + s + `"`
		}
		if rng.IntN(3) == 0 {
			s = "*" + s
		}
		if rng.IntN(3) == 0 {
			s += "*"
		}
		if rng.IntN(2) == 0 {
			s = strings.ToUpper(s)
		}
		terms = append(terms, s)
	}
	return strings.Join(terms, " ")
}

func containsInt(s []int, v int) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

func TestBuildRejectsBadTable(t *testing.T) {
	var ix Index
	arc := logindextest.Gzip([]byte("one\ntwo\n"), 4<<20)
	r := bytes.NewReader(arc)
	_, blocks, err := logindex.ParseHeader(r)
	if err != nil {
		t.Fatal(err)
	}
	blocks[0].RawLen++
	if _, err := ix.Build(context.Background(), r, blocks); err == nil {
		t.Fatal("RawLen past the block's end: want an error")
	}
}

// The index holds a line's visible text, so colour codes and stream prefixes
// don't glue onto the words next to them.
func TestBuildIndexesVisibleText(t *testing.T) {
	var ix Index
	_, blocks, sk := build(t, &ix, []byte("\x1b[31mERROR\x1b[0m disk\n[ERR] Traceback\n[2026-11-25 10:00:00] [SYSTEM] retrying\n"), 0)
	for _, q := range []string{"ERROR", "disk", "Traceback", "retrying", "Trace*"} {
		if got := probeSketch(t, &ix, blocks, sk, q); len(got) != 1 {
			t.Errorf("probe(%q) = %v, want the one block", q, got)
		}
	}
}
