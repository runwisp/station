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

