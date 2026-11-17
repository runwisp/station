package bloomshard

import (
	"context"
	"fmt"
	"io"

	"github.com/runwisp/station-backend/internal/logindex"
)

// mergeWindow is how many bytes of rows a merge holds at once across its
// sources: each reads its rows in windows of its share, at least a row.
const mergeWindow = 16 << 20

// Merge implements logindex.Index. It reads each source's directory and
// records up front, about 1% of a day shard plus 150 bytes an entry, and
// its rows a window at a time while writing, so memory stays far below the
// size of the shards.
func (*Index) Merge(ctx context.Context, srcs []logindex.ShardSource, keep func(runID string) bool) (logindex.Merged, error) {
	type kept struct {
		outEntry
		run  string
		src  int
		seg0 int // its first segment in its source
	}
	var all []kept
	dirs := make([]*directory, len(srcs))
	for i, src := range srcs {
		d, err := readDirectory(src.R, src.Size)
		if err != nil {
			return logindex.Merged{}, err
		}
		dirs[i] = d
		start, end := d.rowOff[2*rows], d.rowOff[2*rows+1]
		recs, err := readAt(src.R, start, end-start)
		if err != nil {
			return logindex.Merged{}, fmt.Errorf("bloomshard: read shard records: %w", err)
		}
		for _, e := range d.entries {
			rec := recs[e.recOff-start : e.recOff-start+e.recLen]
			if run := recordRunID(rec); keep(run) {
				all = append(all, kept{outEntry: outEntry{task: d.tasks[e.task], record: rec, segs: d.segs[e.seg0:e.seg1]}, run: run, src: i, seg0: e.seg0})
			}
		}
	}
	sortEntries(all, func(k *kept) (string, string) { return k.task, k.run })
	out := make([]outEntry, len(all))
	var from []segRef // each output segment's source segment
	for i, k := range all {
		out[i] = k.outEntry
		for j := range k.segs {
			from = append(from, segRef{k.src, k.seg0 + j})
		}
	}
	rw := newRowWindows(ctx, srcs, dirs)
	return logindex.Merged{
		Entries: len(out),
		Size:    shardSize(out),
		Write: func(w io.Writer) error {
			return writeShard(w, out, 0, func(a, s int) ([]byte, error) { return rw.chunk(a, from[s]) })
		},
	}, nil
}

type segRef struct{ src, seg int }

// rowWindows serves the chunks of the sources' rows, row by row.
type rowWindows struct {
	ctx  context.Context
	srcs []rowWindow
}

type rowWindow struct {
	src    logindex.ShardSource
	dir    *directory
	budget int64
	// buf holds rows [w0, w1).
	buf    []byte
	w0, w1 int
	// row is the row offs index: offs[s] is where segment s's chunk starts
	// in it, offs[len] its end.
	row  int
	offs []int
}

func newRowWindows(ctx context.Context, srcs []logindex.ShardSource, dirs []*directory) *rowWindows {
	rw := &rowWindows{ctx: ctx, srcs: make([]rowWindow, len(srcs))}
	for i := range srcs {
		rw.srcs[i] = rowWindow{src: srcs[i], dir: dirs[i], budget: mergeWindow / int64(len(srcs)), row: -1}
	}
	return rw
}

func (rw *rowWindows) chunk(a int, ref segRef) ([]byte, error) {
	w := &rw.srcs[ref.src]
	if w.row != a {
		if err := rw.ctx.Err(); err != nil {
			return nil, err
		}
		if err := w.load(a); err != nil {
			return nil, err
		}
	}
	return w.rowBytes(a)[w.offs[ref.seg]:w.offs[ref.seg+1]], nil
}

func (w *rowWindow) rowBytes(a int) []byte {
	base := w.dir.rowOff[w.w0]
	return w.buf[w.dir.rowOff[a]-base : w.dir.rowOff[a+1]-base]
}

// load makes row a current: reads it, and the rows after it that fit the
// window, unless the window holds it, then finds its chunks.
func (w *rowWindow) load(a int) error {
	if a < w.w0 || a >= w.w1 {
		end := a + 1
		for end < 2*rows && w.dir.rowOff[end+1]-w.dir.rowOff[a] <= w.budget {
			end++
		}
		n := w.dir.rowOff[end] - w.dir.rowOff[a]
		if int64(cap(w.buf)) < n {
			w.buf = make([]byte, n)
		}
		w.buf = w.buf[:n]
		if _, err := io.ReadFull(io.NewSectionReader(w.src.R, w.dir.rowOff[a], n), w.buf); err != nil {
			return fmt.Errorf("bloomshard: read shard rows: %w", err)
		}
		w.w0, w.w1 = a, end
	}
	row := w.rowBytes(a)
	w.offs = append(w.offs[:0], 0)
	for range w.dir.segs {
		_, whole, _, err := nextChunk(row[w.offs[len(w.offs)-1]:])
		if err != nil {
			return errShard
		}
		w.offs = append(w.offs, w.offs[len(w.offs)-1]+len(whole))
	}
	if w.offs[len(w.offs)-1] != len(row) {
		return errShard
	}
	w.row = a
	return nil
}
