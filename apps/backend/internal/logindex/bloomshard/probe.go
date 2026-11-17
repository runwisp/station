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

