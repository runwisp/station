// Package bloomshard is the default logindex.Index (named for the Bloom
// filters of its first format): per-block key sketches packed into day
// shards, laid out so a search reads only the part of a shard its keys can
// be in. Standard library only.
//
// Keys. Build folds each line as logquery does (strings.ToLower, rune for
// rune) and splits it into words of letters and digits. Every word of 3 or
// more runes is a word key; every 3 consecutive runes inside a word are a
// trigram key, except trigrams of hex digits only (0-9, a-f): IDs and
// numbers hold every one of those, so they narrow nothing and would be
// most of the trigrams. A query uses its complete words as word keys and
// the trigrams of words touching a * (logquery.Keys), hex-only ones
// skipped. A block passes when every key of every term is present. Where a
// segment over its cap codes words coarsely, a probe also checks the
// trigrams of the complete words (queryHashes).
//
// Sets. A segment (one block, or maxSegmentRaw of an unblocked one) keeps
// each kind of key as a set of fingerprints split into 64 rows by the key's
// hash: a key of hash h is in row h>>58 and has fingerprint
// hi64((h<<6) * U), U = rowKeys<<b, rowKeys = ceil(keys/64). A row holds
// its fingerprints sorted and Rice-coded with parameter b, so a key costs
// about b+2 bits and is falsely present with probability about 2^-b. b is
// 13 for words and 3 for trigrams, lowered for a segment over its size cap
// of max(3 KiB, 10% of its compressed size): the false positive rate rises,
// no key is dropped.
//
// A probe of one key reads one row: 1/64 of the layer. A shard stores each
// row of every segment next to the same row of the others (shard.go).
//
// Chunk: one segment's row: uvarint L, then L bytes of Rice code (LSB
// first; a fingerprint's delta from the previous one, its quotient by 2^b in
// unary as ones ended by a zero, then its low b bits), zero padded.
//
// Sketch (one archive), version 2: a version byte, then segments to the end:
//
//	uvarint block index (into the entry's blocks; segments ascend)
//	byte b, uvarint rowKeys for trigrams; the same for words
//	64 trigram chunks, then 64 word chunks
package bloomshard

import (
	"encoding/binary"
	"errors"
	"math/bits"

	"github.com/runwisp/station-backend/internal/logindex"
	"github.com/runwisp/station-backend/internal/logquery"
)

const sketchVersion = 2

const (
	// rows is how many rows each layer is split into; rowShift picks a
	// hash's row.
	rows     = 64
	rowShift = 58
	// layers: trigram rows come first, then word rows.
	layerTri  = 0
	layerWord = 1
	// maxTriB and maxWordB are the Rice parameters when a segment is under
	// its cap: 12.5% and 0.012% false positives per key. Words carry IDs,
	// which are searched one key at a time over a million runs a month.
	maxTriB  = 3
	maxWordB = 13
	// minCapBits is the smallest cap of a segment: a short run's keys at
	// the full parameters fit under it.
	minCapBits = 24 << 10
	// maxB bounds a Rice parameter read back, so codes fit the bit reader.
	maxB = 32
	// chunkOverheadBits is about what a chunk costs besides its codes: its
	// length byte and padding.
	chunkOverheadBits = 12
)

var errCorrupt = errors.New("bloomshard: corrupt sketch")

// segMeta is how one segment's sets are coded, and how many bytes each
// layer of it takes (the sum of its 64 chunks, length prefixes included).
type segMeta struct {
	block   int
	b       [2]byte
	rowKeys [2]uint64
	bytes   [2]int64
}

// universe is the fingerprint range of one row of layer l.
func (s *segMeta) universe(l int) uint64 { return s.rowKeys[l] << s.b[l] }

// fingerprint is h's fingerprint in a row of universe u.
func fingerprint(h, u uint64) uint64 {
	hi, _ := bits.Mul64(h<<6, u)
	return hi
}

func rowOf(h uint64) int { return int(h >> rowShift) }

func mix(h uint64) uint64 {
	h ^= h >> 33
	h *= 0xff51afd7ed558ccd
	h ^= h >> 33
	h *= 0xc4ceb9fe1a85ec53
	h ^= h >> 33
	return h
}

// hashBytes is FNV-1a, mixed. It hashes words and non-ASCII trigrams.
func hashBytes[T string | []byte](b T) uint64 {
	h := uint64(14695981039346656037)
	for i := 0; i < len(b); i++ {
		h ^= uint64(b[i])
		h *= 1099511628211
	}
	return mix(h)
}

// hashASCIITri hashes a trigram of three ASCII bytes packed into 24 bits.
func hashASCIITri(code uint32) uint64 { return mix(uint64(code) | 1<<32) }

// hexByte marks the ASCII bytes a hex-only trigram is made of.
var hexByte = func() (t [256]bool) {
	for _, c := range "0123456789abcdef" {
		t[c] = true
	}
	return t
}()

// hexTri reports a trigram of three ASCII bytes made of hex digits only.
func hexTri(code uint32) bool {
	return hexByte[code>>16&0xff] && hexByte[code>>8&0xff] && hexByte[code&0xff]
}

// queryHashes are a query's keys, hashed once per query. A block must hold
// every one of them, whichever term it came from. keys are by layer.
// wordTris are the trigrams (in the trigram layer) of the complete words:
// a block holding a word holds its trigrams, so they add nothing where words
// are coded at maxWordB, but in a segment over its cap, whose words are
// coded coarser, they cut a word's false positives several times over.
type queryHashes struct {
	keys     [2][]uint64
	wordTris []uint64
}

func hashQuery(q logquery.Query) queryHashes {
	var qh queryHashes
	for _, k := range q.Keys() {
		for _, w := range k.Words {
			qh.keys[layerWord] = append(qh.keys[layerWord], hashBytes(w))
			rs := []rune(w)
			for i := 0; i+3 <= len(rs); i++ {
				qh.wordTris = appendTri(qh.wordTris, string(rs[i:i+3]))
			}
		}
		for _, t := range k.Trigrams {
			qh.keys[layerTri] = appendTri(qh.keys[layerTri], t)
		}
	}
	return qh
}

// appendTri appends the hash of trigram t as Build hashes it, unless it is
// one of the hex-only trigrams Build leaves out.
func appendTri(hs []uint64, t string) []uint64 {
	if len(t) != 3 {
		return append(hs, hashBytes(t))
	}
	if code := uint32(t[0])<<16 | uint32(t[1])<<8 | uint32(t[2]); !hexTri(code) {
		return append(hs, hashASCIITri(code))
	}
	return hs
}

// appendChunk appends one row's chunk: fps sorted ascending, coded with b.
func appendChunk(out []byte, fps []uint64, b byte) []byte {
	var w bitWriter
	prev := uint64(0)
	for i, fp := range fps {
		if i > 0 && fp == prev {
			continue
		}
		d := fp - prev
		prev = fp
		w.unary(d >> b)
		w.bits(d&(1<<b-1), b)
	}
	w.flush()
	out = binary.AppendUvarint(out, uint64(len(w.out)))
	return append(out, w.out...)
}

// nextChunk splits the chunk at the head of b from the rest: its code, and
// all of it with its length prefix.
func nextChunk(b []byte) (code, whole, rest []byte, err error) {
	n, k := binary.Uvarint(b)
	if k <= 0 || n > uint64(len(b)-k) {
		return nil, nil, nil, errCorrupt
	}
	end := k + int(n)
	return b[k:end:end], b[:end:end], b[end:], nil
}

// chunkHas reports whether a chunk coded with b holds fingerprint fp.
func chunkHas(code []byte, b byte, fp uint64) bool {
	r := bitReader{b: code, n: len(code) * 8}
	acc := uint64(0)
	for {
		q, ok := r.unary()
		if !ok {
			return false
		}
		rem, ok := r.bits(b)
		if !ok {
			return false
		}
		// The padding reads as zero deltas, which repeat a fingerprint
		// already passed.
		acc += q<<b | rem
		if acc >= fp {
			return acc == fp
		}
	}
}

// bitWriter writes bits LSB first.
type bitWriter struct {
	out  []byte
	acc  uint64
	nacc uint
}

func (w *bitWriter) bits(v uint64, n byte) {
	w.acc |= v << w.nacc
	w.nacc += uint(n)
	for w.nacc >= 8 {
		w.out = append(w.out, byte(w.acc))
		w.acc >>= 8
		w.nacc -= 8
	}
}

func (w *bitWriter) unary(q uint64) {
	for ; q >= 32; q -= 32 {
		w.bits(1<<32-1, 32)
	}
	w.bits(1<<q-1, byte(q)+1) // q ones, then a zero
}

func (w *bitWriter) flush() {
	if w.nacc > 0 {
		w.out = append(w.out, byte(w.acc))
		w.acc, w.nacc = 0, 0
	}
}

// bitReader reads what bitWriter wrote.
type bitReader struct {
	b      []byte
	pos, n int // in bits
}

// peek returns up to 57 bits from pos, zeros past the end.
func (r *bitReader) peek() uint64 {
	i := r.pos >> 3
	var v uint64
	if i+8 <= len(r.b) {
		v = binary.LittleEndian.Uint64(r.b[i:])
	} else {
		for j := len(r.b) - 1; j >= i; j-- {
			v = v<<8 | uint64(r.b[j])
		}
	}
	return v >> (r.pos & 7)
}

func (r *bitReader) unary() (uint64, bool) {
	var q uint64
	for {
		v := r.peek()
		ones := bits.TrailingZeros64(^v)
		if ones < 57 {
			if r.pos+ones+1 > r.n {
				return 0, false
			}
			r.pos += ones + 1
			return q + uint64(ones), true
		}
		r.pos += 57
		q += 57
		if r.pos > r.n {
			return 0, false
		}
	}
}

func (r *bitReader) bits(n byte) (uint64, bool) {
	if r.pos+int(n) > r.n {
		return 0, false
	}
	v := r.peek() & (1<<n - 1)
	r.pos += int(n)
	return v, true
}

// reader decodes the sketch and shard formats; the first error sticks.
type reader struct {
	b   []byte
	err error
}

func (r *reader) fail() {
	r.err, r.b = errCorrupt, nil
}

func (r *reader) uvarint() uint64 {
	v, n := binary.Uvarint(r.b)
	if n <= 0 {
		r.fail()
		return 0
	}
	r.b = r.b[n:]
	return v
}

func (r *reader) varint() int64 {
	v, n := binary.Varint(r.b)
	if n <= 0 {
		r.fail()
		return 0
	}
	r.b = r.b[n:]
	return v
}

func (r *reader) bytes(n uint64) []byte {
	if n > uint64(len(r.b)) {
		r.fail()
		return nil
	}
	b := r.b[:n:n]
	r.b = r.b[n:]
	return b
}

func (r *reader) byte() byte {
	if b := r.bytes(1); b != nil {
		return b[0]
	}
	return 0
}

func (r *reader) str() string { return string(r.bytes(r.uvarint())) }

// sketchSegment is one segment of a sketch: its coding, and the 2*rows
// chunks that follow, trigram rows first.
type sketchSegment struct {
	segMeta
	chunks []byte
}

// parseSketch splits a sketch into its segments.
func parseSketch(s logindex.Sketch) ([]sketchSegment, error) {
	if len(s) == 0 || s[0] != sketchVersion {
		return nil, errCorrupt
	}
	var out []sketchSegment
	r := reader{b: s[1:]}
	for len(r.b) > 0 && r.err == nil {
		var seg sketchSegment
		seg.block = int(r.uvarint())
		for l := range 2 {
			seg.b[l] = r.byte()
			seg.rowKeys[l] = r.uvarint()
		}
		if r.err != nil {
			break
		}
		start, rest := r.b, r.b
		for l := range 2 {
			n := len(rest)
			for range rows {
				var err error
				if _, _, rest, err = nextChunk(rest); err != nil {
					return nil, err
				}
			}
			seg.bytes[l] = int64(n - len(rest))
		}
		seg.chunks = start[:len(start)-len(rest)]
		r.b = rest
		if len(out) > 0 && out[len(out)-1].block > seg.block || seg.b[0] > maxB || seg.b[1] > maxB {
			return nil, errCorrupt
		}
		out = append(out, seg)
	}
	if r.err != nil {
		return nil, errCorrupt
	}
	return out, nil
}
