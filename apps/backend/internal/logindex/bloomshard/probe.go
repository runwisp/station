package bloomshard

// probe.go is the read path: which entries of a shard may match a query.

import (
	"cmp"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/runwisp/station-backend/internal/logindex"
	"github.com/runwisp/station-backend/internal/logquery"
)

// Candidates implements logindex.Index.
func (*Index) Candidates(shard io.ReaderAt, size int64, q logquery.Query, f logindex.Filter) ([]logindex.Candidate, error) {
	d, err := readDirectory(shard, size)
	if err != nil {
		return nil, err
	}
	pass := make([]bool, len(d.segs))
	alive := 0
	for _, e := range d.entries {
		if len(f.TaskIDs) == 0 || slices.Contains(f.TaskIDs, d.tasks[e.task]) {
			for s := e.seg0; s < e.seg1; s++ {
				pass[s] = true
			}
			alive += e.seg1 - e.seg0
		}
	}
	for _, rr := range probeRuns(hashQuery(q)) {
		if alive == 0 {
			return nil, nil
		}
		if rr.coarse && !coarsePass(d.segs, pass) {
			continue
		}
		a0 := rr.layer*rows + rr.rows[0].row
		a1 := rr.layer*rows + rr.rows[len(rr.rows)-1].row + 1
		buf, err := readAt(shard, d.rowOff[a0], d.rowOff[a1]-d.rowOff[a0])
		if err != nil {
			return nil, fmt.Errorf("bloomshard: read shard rows: %w", err)
		}
		for _, pr := range rr.rows {
			a := rr.layer*rows + pr.row
			row := buf[d.rowOff[a]-d.rowOff[a0] : d.rowOff[a+1]-d.rowOff[a0]]
			if alive, err = probeRow(d.segs, row, rr.layer, pr.hashes, pass, alive); err != nil {
				return nil, err
			}
		}
	}
	return readCandidates(shard, d, pass, f)
}

// probeRow drops from pass the segments whose chunk in row (of layer l)
// lacks any of hs, and returns how many still pass.
func probeRow(segs []segMeta, row []byte, l int, hs []uint64, pass []bool, alive int) (int, error) {
	for s := range segs {
		code, _, rest, err := nextChunk(row)
		if err != nil {
			return 0, errShard
		}
		row = rest
		if !pass[s] {
			continue
		}
		u := segs[s].universe(l)
		for _, h := range hs {
			if u == 0 || !chunkHas(code, segs[s].b[l], fingerprint(h, u)) {
				pass[s] = false
				alive--
				break
			}
		}
	}
	if len(row) != 0 {
		return 0, errShard
	}
	return alive, nil
}

// coarsePass reports whether a segment still passing codes its words below
// maxWordB, so the trigrams of the query's words can still drop it.
func coarsePass(segs []segMeta, pass []bool) bool {
	for s, ok := range pass {
		if ok && segs[s].b[layerWord] < maxWordB {
			return true
		}
	}
	return false
}

// probeRow is one row to probe and the keys in it; a probeRun is rows of
// one layer read together. coarse marks the rows of the words' trigrams.
type (
	probeRowKeys struct {
		row    int
		hashes []uint64
	}
	probeRun struct {
		layer  int
		coarse bool
		rows   []probeRowKeys
	}
)

// probeRuns plans the reads of a probe: the rows qh's keys are in, words
// first (they narrow most), then trigrams, then the words' trigrams, at most
// maxProbeRows, adjacent rows read together.
func probeRuns(qh queryHashes) []probeRun {
	var out []probeRun
	budget := maxProbeRows
	for _, g := range []struct {
		layer  int
		coarse bool
		hs     []uint64
	}{{layerWord, false, qh.keys[layerWord]}, {layerTri, false, qh.keys[layerTri]}, {layerTri, true, qh.wordTris}} {
		byRow := map[int][]uint64{}
		var order []int
		for _, h := range g.hs {
			r := rowOf(h)
			if _, ok := byRow[r]; !ok {
				if budget == 0 {
					continue
				}
				budget--
				order = append(order, r)
			}
			byRow[r] = append(byRow[r], h)
		}
		slices.Sort(order)
		for i, r := range order {
			if i == 0 || r != order[i-1]+1 {
				out = append(out, probeRun{layer: g.layer, coarse: g.coarse})
			}
			run := &out[len(out)-1]
			run.rows = append(run.rows, probeRowKeys{row: r, hashes: byRow[r]})
		}
	}
	return out
}

// readCandidates reads the records of the entries with a segment in pass,
// those close together in one read, and returns those f admits, newest
// first.
func readCandidates(shard io.ReaderAt, d *directory, pass []bool, f logindex.Filter) ([]logindex.Candidate, error) {
	var want []int // entries
	for i, e := range d.entries {
		if slices.Contains(pass[e.seg0:e.seg1], true) {
			want = append(want, i)
		}
	}
	var out []logindex.Candidate
	for len(want) > 0 {
		n := 1
		for n < len(want) && d.entries[want[n]].recOff-(d.entries[want[n-1]].recOff+d.entries[want[n-1]].recLen) <= maxGap {
			n++
		}
		first, last := d.entries[want[0]], d.entries[want[n-1]]
		buf, err := readAt(shard, first.recOff, last.recOff+last.recLen-first.recOff)
		if err != nil {
			return nil, fmt.Errorf("bloomshard: read shard records: %w", err)
		}
		for _, i := range want[:n] {
			de := d.entries[i]
			e, err := parseRecord(buf[de.recOff-first.recOff:de.recOff-first.recOff+de.recLen], d.tasks[de.task])
			if err != nil {
				return nil, err
			}
			if !f.Admits(&e) {
				continue
			}
			c := logindex.Candidate{Entry: e}
			for s := de.seg0; s < de.seg1; s++ {
				blk := d.segs[s].block
				if pass[s] && blk < len(e.Blocks) && (len(c.Matched) == 0 || c.Matched[len(c.Matched)-1] != blk) {
					c.Matched = append(c.Matched, blk)
				}
			}
			if len(c.Matched) > 0 {
				out = append(out, c)
			}
		}
		want = want[n:]
	}
	slices.SortFunc(out, func(a, b logindex.Candidate) int {
		return cmp.Or(cmp.Compare(b.Entry.Started, a.Entry.Started), strings.Compare(b.Entry.RunID, a.Entry.RunID))
	})
	return out, nil
}
