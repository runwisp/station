package bloomshard

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"slices"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/runwisp/station-backend/internal/logindex"
	"github.com/runwisp/station-backend/internal/logquery"
)

// maxSegmentRaw is how much text one segment covers at most. The daemon's
// blocks are about 4 MiB, so a block is one segment; an archive without a
// block table is cut into segments here.
const maxSegmentRaw = 8 << 20

// ctxEvery is how many lines pass between cancellation checks.
const ctxEvery = 4096

// Index is the bloomshard logindex.Index. The zero value is ready to use and
// safe for concurrent use.
type Index struct {
	builders sync.Pool
}

var _ logindex.Index = (*Index)(nil)

// Build implements logindex.Index.
func (ix *Index) Build(ctx context.Context, archive io.Reader, blocks []logindex.Block) (logindex.Sketch, error) {
	b, _ := ix.builders.Get().(*builder)
	if b == nil {
		b = &builder{seen: make([]uint64, 1<<24/64)}
	}
	defer func() {
		b.reset() // a failed Build leaves keys behind
		ix.builders.Put(b)
	}()
	b.out = append(b.out[:0], sketchVersion)

	src := &countingReader{r: archive}
	var line int64
	for i := range blocks {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		blk := &blocks[i]
		blk.FirstLine = line
		var comp io.Reader = src
		if blk.Seekable {
			comp = io.LimitReader(src, blk.CompLen)
		}
		raw := &tailReader{r: logindex.OpenBlock(comp, *blk)}
		sc := logquery.NewLineScanner(raw)
		segStart, segRaw, segs := src.n, 0, 0
		for sc.Scan() {
			if line++; line%ctxEvery == 0 {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
			}
			b.addLine(logquery.Visible(sc.Text()))
			if segRaw += len(sc.Bytes()) + 1; segRaw >= maxSegmentRaw {
				b.flushSegment(i, src.n-segStart)
				segStart, segRaw, segs = src.n, 0, segs+1
			}
		}
		if err := sc.Err(); err != nil {
			return nil, fmt.Errorf("bloomshard: block %d: %w", i, err)
		}
		if blk.Seekable {
			if _, err := io.Copy(io.Discard, comp); err != nil {
				return nil, fmt.Errorf("bloomshard: block %d: %w", i, err)
			}
			if raw.n != blk.RawLen {
				return nil, fmt.Errorf("bloomshard: block %d holds %d bytes, the table says %d", i, raw.n, blk.RawLen)
			}
		}
		// Line numbers stay right only when every block but the last ends a
		// line; the daemon cuts there.
		if i < len(blocks)-1 && raw.n > 0 && raw.last != '\n' {
			return nil, fmt.Errorf("bloomshard: block %d does not end at a line end", i)
		}
		if segRaw > 0 || segs == 0 {
			b.flushSegment(i, src.n-segStart)
		}
	}
	return slices.Clone(b.out), nil
}

// builder holds one Build's scratch, reused across segments and builds.
type builder struct {
	seen  []uint64 // 2^24-bit set of the segment's ASCII trigrams, hex-only ones left out
	ascii []uint32 // the trigrams set in seen, to insert and then clear
	other keySet   // the segment's non-ASCII trigrams
	words keySet   // the segment's words of 3 or more runes
	word  []byte   // the folded word being read
	out   []byte   // the sketch so far
	// scratch for flushSegment
	hashes, fps []uint64
}

// wordByte marks the folded ASCII bytes that are word chars.
var wordByte = func() (t [utf8.RuneSelf]bool) {
	for c := range utf8.RuneSelf {
		t[c] = unicode.IsLetter(rune(c)) || unicode.IsDigit(rune(c))
	}
	return t
}()

// addLine adds the keys of one line's visible text: it folds rune by rune,
// as strings.ToLower does, splits words as logquery does, and records each
// word of 3 or more runes and each trigram inside a word.
func (b *builder) addLine(line string) {
	w := b.word[:0]
	var (
		runes, asciiRun int
		code            uint32 // the last three ASCII bytes
		s1, s2          int    // offsets in w of the two runes before this one
	)
	for i := 0; i < len(line); {
		cur := len(w)
		r := rune(line[i])
		if r < utf8.RuneSelf {
			i++
			if 'A' <= r && r <= 'Z' {
				r += 'a' - 'A'
			}
		} else {
			var n int
			r, n = utf8.DecodeRuneInString(line[i:])
			i += n
			r = unicode.ToLower(r)
		}
		switch {
		case r < utf8.RuneSelf && wordByte[r]:
			// Some non-ASCII runes fold to ASCII (KELVIN SIGN to k), so
			// this tests the folded rune, as the query side's keys do.
			w = append(w, byte(r))
			code = code<<8 | uint32(r)
			asciiRun++
		case r >= utf8.RuneSelf && (unicode.IsLetter(r) || unicode.IsDigit(r)):
			w = utf8.AppendRune(w, r)
			asciiRun = 0
		default:
			b.endWord(w, runes)
			w, runes, asciiRun = w[:0], 0, 0
			continue
		}
		if runes++; runes >= 3 {
			if asciiRun >= 3 {
				b.addASCIITri(code & 0xffffff)
			} else {
				b.other.add(hashBytes(w[s1:]))
			}
		}
		s1, s2 = s2, cur
	}
	b.endWord(w, runes)
	b.word = w
}

func (b *builder) endWord(w []byte, runes int) {
	if runes >= 3 {
		b.words.add(hashBytes(w))
	}
}

func (b *builder) addASCIITri(code uint32) {
	if hexTri(code) {
		return
	}
	if m := uint64(1) << (code & 63); b.seen[code>>6]&m == 0 {
		b.seen[code>>6] |= m
		b.ascii = append(b.ascii, code)
	}
}

// flushSegment appends the segment's sets to the sketch and resets the
// key sets. comp is roughly how many compressed bytes the segment took.
func (b *builder) flushSegment(block int, comp int64) {
	tri := b.hashes[:0]
	for _, c := range b.ascii {
		tri = append(tri, hashASCIITri(c))
	}
	tri = append(tri, b.other.keys...)
	b.hashes = tri
	keys := [2][]uint64{layerTri: tri, layerWord: b.words.keys}
	bs := riceParams(len(tri), len(b.words.keys), comp)
	b.out = binary.AppendUvarint(b.out, uint64(block))
	var rowKeys [2]uint64
	for l := range 2 {
		rowKeys[l] = uint64((len(keys[l]) + rows - 1) / rows)
		b.out = binary.AppendUvarint(append(b.out, bs[l]), rowKeys[l])
	}
	for l := range 2 {
		b.out = b.appendLayer(b.out, keys[l], bs[l], rowKeys[l]<<bs[l])
	}
	b.reset()
}

// riceParams picks the trigram and word parameters of a segment of nt
// trigrams and nw words that took comp compressed bytes. Over the cap words
// keep at least 3/4 of it; a parameter never drops below 0.
func riceParams(nt, nw int, comp int64) [2]byte {
	cost := func(n int, b byte) int { return n * (int(b) + 2) }
	limit := max(minCapBits, int(comp*8/10)) - 2*rows*chunkOverheadBits
	triNeed, wordNeed := cost(nt, maxTriB), cost(nw, maxWordB)
	if triNeed+wordNeed <= limit {
		return [2]byte{maxTriB, maxWordB}
	}
	limit = max(limit, 0)
	triBits := min(triNeed, max(limit/4, limit-wordNeed))
	return [2]byte{riceParam(triBits, nt, maxTriB), riceParam(limit-triBits, nw, maxWordB)}
}

func riceParam(bits, keys int, maxB byte) byte {
	if keys == 0 {
		return 0
	}
	return byte(min(max(bits/keys-2, 0), int(maxB)))
}

// appendLayer appends one layer's 64 chunks: the keys' fingerprints in
// universe u, by row.
func (b *builder) appendLayer(out []byte, hs []uint64, rb byte, u uint64) []byte {
	fps := b.fps[:0]
	for _, h := range hs {
		fps = append(fps, uint64(rowOf(h))<<rowShift|fingerprint(h, u))
	}
	slices.Sort(fps)
	b.fps = fps
	for r := range rows {
		n := 0
		for n < len(fps) && int(fps[n]>>rowShift) == r {
			fps[n] &= 1<<rowShift - 1
			n++
		}
		out = appendChunk(out, fps[:n], rb)
		fps = fps[n:]
	}
	return out
}

// reset forgets the segment's keys.
func (b *builder) reset() {
	for _, c := range b.ascii {
		b.seen[c>>6] = 0
	}
	b.ascii = b.ascii[:0]
	b.other.reset()
	b.words.reset()
}

// keySet is an open-addressing set of hashes. 0 stands for "empty", so a
// zero hash is stored as 1; a filter can't tell them apart anyway.
type keySet struct {
	slots []uint64 // length a power of two, at most half full
	keys  []uint64 // in insertion order
}

func (s *keySet) add(h uint64) {
	if h == 0 {
		h = 1
	}
	if 2*len(s.keys) >= len(s.slots) {
		s.grow()
	}
	mask := uint64(len(s.slots) - 1)
	for i := h & mask; ; i = (i + 1) & mask {
		switch s.slots[i] {
		case h:
			return
		case 0:
			s.slots[i] = h
			s.keys = append(s.keys, h)
			return
		}
	}
}

func (s *keySet) grow() {
	s.slots = make([]uint64, max(1024, 2*len(s.slots)))
	mask := uint64(len(s.slots) - 1)
	for _, h := range s.keys {
		i := h & mask
		for s.slots[i] != 0 {
			i = (i + 1) & mask
		}
		s.slots[i] = h
	}
}

// reset empties the set, dropping a table far larger than this use needed so
// a big segment doesn't make every later reset slow.
func (s *keySet) reset() {
	if len(s.slots) > 16*max(len(s.keys), 1024) {
		s.slots = nil
	} else {
		clear(s.slots)
	}
	s.keys = s.keys[:0]
}

// countingReader counts the compressed bytes read.
type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// tailReader counts a block's text and keeps its last byte.
type tailReader struct {
	r    io.Reader
	n    int64
	last byte
}

func (t *tailReader) Read(p []byte) (int, error) {
	n, err := t.r.Read(p)
	if n > 0 {
		t.n += int64(n)
		t.last = p[n-1]
	}
	return n, err
}
