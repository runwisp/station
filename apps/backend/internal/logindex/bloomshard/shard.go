package bloomshard

// Shard, version 2, little-endian. Entries are sorted by task id, then run
// id; each has one or more segments.
//
//	trigram rows 0..63, then word rows 0..63: a row is that row's chunk of
//	  every segment, in entry then segment order
//	records, in entry order: run id, runner id, archive key (uvarint
//	  length + bytes); varint started, ended (unix ms); uvarint block count,
//	  then per block uvarint offset, compressed length, raw length, first
//	  line and a flags byte (1 = seekable)
//	directory:
//	  uvarint task count; per task its id (uvarint length + bytes) and
//	  uvarint entry count
//	  per entry: uvarint record length, uvarint segment count; per segment
//	  uvarint block, then per layer (trigrams, words) byte b, uvarint
//	  rowKeys, uvarint bytes
//	  the length of each row, trigram rows then word rows: u32, or uvarint
//	  with flag 1
//	footer: "RWLX", byte version 2, byte flags, 2 zero bytes, u32 entry
//	  count, u32 directory length
//
// Merge writes fixed-width row lengths, so it knows the size of the shard
// before it reads the rows; Pack, which holds them, writes uvarints, which
// keeps a staged one-entry shard small.
//
// A search reads the directory from the end, one row per key it probes,
// then the records of the entries that passed: a few reads per shard, and a
// selective query reads a few percent of it.

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"

	"github.com/runwisp/station-backend/internal/logindex"
)

const (
	shardMagic   = "RWLX"
	shardVersion = 2
	footerLen    = 16
	// tailRead is what a search reads first from a shard's end: the
	// directory of a shard of a thousand entries or so.
	tailRead = 64 << 10
	// maxGap is the widest run of unwanted record bytes a search reads
	// through rather than issuing another ranged read.
	maxGap = 64 << 10
	// maxProbeRows caps the rows one shard probe reads. Keys past it are not
	// probed: more candidates, never fewer.
	maxProbeRows = 8
)

var errShard = errors.New("bloomshard: corrupt shard")

// outEntry is an entry as a shard writes it.
type outEntry struct {
	task   string
	record []byte
	segs   []segMeta
}

func appendRecord(b []byte, e *logindex.Entry) []byte {
	for _, s := range []string{e.RunID, e.RunnerID, e.Key} {
		b = binary.AppendUvarint(b, uint64(len(s)))
		b = append(b, s...)
	}
	b = binary.AppendVarint(b, e.Started)
	b = binary.AppendVarint(b, e.Ended)
	b = binary.AppendUvarint(b, uint64(len(e.Blocks)))
	for _, blk := range e.Blocks {
		for _, v := range []int64{blk.Offset, blk.CompLen, blk.RawLen, blk.FirstLine} {
			b = binary.AppendUvarint(b, uint64(v))
		}
		var flags byte
		if blk.Seekable {
			flags = 1
		}
		b = append(b, flags)
	}
	return b
}

func parseRecord(b []byte, task string) (logindex.Entry, error) {
	r := reader{b: b}
	e := logindex.Entry{TaskID: task}
	e.RunID, e.RunnerID, e.Key = r.str(), r.str(), r.str()
	e.Started, e.Ended = r.varint(), r.varint()
	n := r.uvarint()
	if n > uint64(len(r.b)) {
		return e, errShard
	}
	e.Blocks = make([]logindex.Block, n)
	for j := range e.Blocks {
		e.Blocks[j] = logindex.Block{
			Offset: int64(r.uvarint()), CompLen: int64(r.uvarint()),
			RawLen: int64(r.uvarint()), FirstLine: int64(r.uvarint()),
			Seekable: r.byte()&1 != 0,
		}
	}
	if r.err != nil || len(r.b) != 0 {
		return e, errShard
	}
	return e, nil
}

// recordRunID reads the run id a record starts with.
func recordRunID(b []byte) string {
	r := reader{b: b}
	return r.str()
}

// flagVarintRows marks row lengths written as uvarints.
const flagVarintRows = 1

// appendDirectory appends the directory of es. With fixed-width row lengths
// rowLen may be zeros, to size it.
func appendDirectory(b []byte, es []outEntry, rowLen *[2 * rows]uint32, flags byte) []byte {
	var tasks []int // entries per task
	for i := range es {
		if i == 0 || es[i].task != es[i-1].task {
			tasks = append(tasks, 0)
		}
		tasks[len(tasks)-1]++
	}
	b = binary.AppendUvarint(b, uint64(len(tasks)))
	i := 0
	for _, n := range tasks {
		b = binary.AppendUvarint(b, uint64(len(es[i].task)))
		b = append(b, es[i].task...)
		b = binary.AppendUvarint(b, uint64(n))
		i += n
	}
	for _, e := range es {
		b = binary.AppendUvarint(b, uint64(len(e.record)))
		b = binary.AppendUvarint(b, uint64(len(e.segs)))
		for _, s := range e.segs {
			b = binary.AppendUvarint(b, uint64(s.block))
			for l := range 2 {
				b = append(b, s.b[l])
				b = binary.AppendUvarint(b, s.rowKeys[l])
				b = binary.AppendUvarint(b, uint64(s.bytes[l]))
			}
		}
	}
	for _, n := range rowLen {
		if flags&flagVarintRows != 0 {
			b = binary.AppendUvarint(b, uint64(n))
		} else {
			b = binary.LittleEndian.AppendUint32(b, n)
		}
	}
	return b
}

// shardSize is how many bytes writeShard writes for es with fixed-width row
// lengths.
func shardSize(es []outEntry) int64 {
	n := int64(len(appendDirectory(nil, es, &[2 * rows]uint32{}, 0)) + footerLen)
	for _, e := range es {
		n += int64(len(e.record))
		for _, s := range e.segs {
			n += s.bytes[0] + s.bytes[1]
		}
	}
	return n
}

// writeShard writes es as a shard. chunk(a, s) returns segment s's chunk
// of row a (trigram rows 0..63, then word rows), length prefix included; it
// is called row by row, segments in order.
func writeShard(w io.Writer, es []outEntry, flags byte, chunk func(a, s int) ([]byte, error)) error {
	if len(es) > math.MaxUint32 {
		return errors.New("bloomshard: too many entries for one shard")
	}
	var segs []*segMeta
	for i := range es {
		for j := range es[i].segs {
			segs = append(segs, &es[i].segs[j])
		}
	}
	bw := bufio.NewWriterSize(w, 256<<10)
	var rowLen [2 * rows]uint32
	got := make([][2]int64, len(segs))
	for a := range 2 * rows {
		var n int64
		for s := range segs {
			c, err := chunk(a, s)
			if err != nil {
				return err
			}
			if _, err := bw.Write(c); err != nil {
				return err
			}
			n += int64(len(c))
			got[s][a/rows] += int64(len(c))
		}
		if n > math.MaxUint32 {
			return errors.New("bloomshard: shard row too long")
		}
		rowLen[a] = uint32(n)
	}
	for s, seg := range segs {
		if got[s] != seg.bytes {
			return errShard // a source disagrees with its own directory
		}
	}
	for _, e := range es {
		if _, err := bw.Write(e.record); err != nil {
			return err
		}
	}
	dir := appendDirectory(nil, es, &rowLen, flags)
	if len(dir) > math.MaxUint32 {
		return errors.New("bloomshard: shard directory too long")
	}
	footer := append([]byte(shardMagic), shardVersion, flags, 0, 0)
	footer = binary.LittleEndian.AppendUint32(footer, uint32(len(es)))
	footer = binary.LittleEndian.AppendUint32(footer, uint32(len(dir)))
	if _, err := bw.Write(dir); err != nil {
		return err
	}
	if _, err := bw.Write(footer); err != nil {
		return err
	}
	return bw.Flush()
}

func sortEntries[T any](es []T, key func(*T) (task, run string)) {
	slices.SortFunc(es, func(a, b T) int {
		at, ar := key(&a)
		bt, br := key(&b)
		return cmp.Or(strings.Compare(at, bt), strings.Compare(ar, br))
	})
}

// Pack implements logindex.Index.
func (*Index) Pack(entries []logindex.Entry) ([]byte, error) {
	es := slices.Clone(entries)
	sortEntries(es, func(e *logindex.Entry) (string, string) { return e.TaskID, e.RunID })
	out := make([]outEntry, len(es))
	var chunks [][]byte // per segment, its chunks not yet written
	for i := range es {
		segs, err := parseSketch(es[i].Sketch)
		if err != nil {
			return nil, fmt.Errorf("bloomshard: run %s: %w", es[i].RunID, err)
		}
		out[i] = outEntry{task: es[i].TaskID, record: appendRecord(nil, &es[i])}
		for _, s := range segs {
			out[i].segs = append(out[i].segs, s.segMeta)
			chunks = append(chunks, s.chunks)
		}
	}
	var buf bytes.Buffer
	buf.Grow(int(shardSize(out)))
	err := writeShard(&buf, out, flagVarintRows, func(_, s int) ([]byte, error) {
		_, c, rest, err := nextChunk(chunks[s])
		chunks[s] = rest
		return c, err
	})
	return buf.Bytes(), err
}

// directory is a shard's directory, read.
type directory struct {
	tasks   []string
	entries []dirEntry
	segs    []segMeta
	// rowOff are where the rows start, then the records, then the directory.
	rowOff [2*rows + 2]int64
}

type dirEntry struct {
	task           int // into tasks
	recOff, recLen int64
	seg0, seg1     int // its segments, segs[seg0:seg1]
}

// readDirectory reads a shard's directory from its end: one read, or two
// for a directory past tailRead.
func readDirectory(shard io.ReaderAt, size int64) (*directory, error) {
	if size < footerLen {
		return nil, errShard
	}
	n := min(size, tailRead)
	tail, err := readAt(shard, size-n, n)
	if err != nil {
		return nil, fmt.Errorf("bloomshard: read shard directory: %w", err)
	}
	f := tail[n-footerLen:]
	if string(f[:4]) != shardMagic || f[4] != shardVersion {
		return nil, fmt.Errorf("bloomshard: not a version %d shard", shardVersion)
	}
	count := int64(binary.LittleEndian.Uint32(f[8:]))
	dlen := int64(binary.LittleEndian.Uint32(f[12:]))
	if dlen+footerLen > size || count > dlen {
		return nil, errShard
	}
	var dir []byte
	if dlen+footerLen <= n {
		dir = tail[n-footerLen-dlen : n-footerLen]
	} else if dir, err = readAt(shard, size-footerLen-dlen, dlen); err != nil {
		return nil, fmt.Errorf("bloomshard: read shard directory: %w", err)
	}
	return parseDirectory(dir, count, size-footerLen-dlen, f[5])
}

func parseDirectory(b []byte, count, dirOff int64, flags byte) (*directory, error) {
	d := &directory{entries: make([]dirEntry, count)}
	r := reader{b: b}
	ntasks := r.uvarint()
	if ntasks > uint64(len(r.b)) {
		return nil, errShard
	}
	counts := make([]uint64, ntasks)
	total := uint64(0)
	for i := range counts {
		d.tasks = append(d.tasks, r.str())
		counts[i] = r.uvarint()
		total += counts[i]
	}
	if r.err != nil || total != uint64(count) {
		return nil, errShard
	}
	task := 0
	for i := range d.entries {
		for counts[task] == 0 {
			task++
		}
		counts[task]--
		e := &d.entries[i]
		e.task = task
		e.recLen = int64(r.uvarint())
		nseg := r.uvarint()
		if nseg > uint64(len(r.b)) {
			return nil, errShard
		}
		e.seg0 = len(d.segs)
		for range nseg {
			s := segMeta{block: int(r.uvarint())}
			for l := range 2 {
				s.b[l], s.rowKeys[l], s.bytes[l] = r.byte(), r.uvarint(), int64(r.uvarint())
				if s.b[l] > maxB {
					return nil, errShard
				}
			}
			d.segs = append(d.segs, s)
		}
		e.seg1 = len(d.segs)
	}
	var layer [2]int64
	for a := range 2 * rows {
		var n int64
		switch {
		case flags&flagVarintRows != 0:
			n = int64(r.uvarint())
		case len(r.b) >= 4:
			n = int64(binary.LittleEndian.Uint32(r.b))
			r.b = r.b[4:]
		default:
			return nil, errShard
		}
		d.rowOff[a+1] = d.rowOff[a] + n
		layer[a/rows] += n
	}
	if r.err != nil || len(r.b) != 0 {
		return nil, errShard
	}
	var segBytes [2]int64
	for _, s := range d.segs {
		segBytes[0] += s.bytes[0]
		segBytes[1] += s.bytes[1]
	}
	off := d.rowOff[2*rows]
	for i := range d.entries {
		d.entries[i].recOff = off
		off += d.entries[i].recLen
	}
	d.rowOff[2*rows+1] = off
	if segBytes != layer || off != dirOff {
		return nil, errShard
	}
	return d, nil
}

// readAt reads exactly n bytes at off. ReadAt may report io.EOF along with a
// full read that ends the source.
func readAt(r io.ReaderAt, off, n int64) ([]byte, error) {
	buf := make([]byte, n)
	k, err := r.ReadAt(buf, off)
	if k == len(buf) {
		return buf, nil
	}
	if err == nil || err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	return nil, err
}
