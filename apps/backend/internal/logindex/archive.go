package logindex

import (
	"compress/flate"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// Gzip header flags (RFC 1952).
const (
	flagHCRC    = 1 << 1
	flagExtra   = 1 << 2
	flagName    = 1 << 3
	flagComment = 1 << 4
)

// ParseHeader reads an archive's gzip header from r, consuming exactly its
// bytes, so r is left at the deflate data, deflateStart bytes in.
//
// The daemon cuts an archive into blocks: it restarts the compressor (a
// fresh flate.Writer after a Flush) at a line end every 4 MiB or so, so each
// block decodes on its own from its offset and the archive stays one gzip
// member that any gzip reader reads whole. The block table rides in the
// FEXTRA subfield SI1='R' SI2='B' as [version 1][uvarint compLen, uvarint
// rawLen]..., one pair per block; offsets follow from deflateStart. An
// archive without the table, or with a table version this code doesn't know,
// is one block that is not Seekable.
func ParseHeader(r io.Reader) (deflateStart int64, blocks []Block, err error) {
	var h [10]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return 0, nil, fmt.Errorf("logindex: read gzip header: %w", err)
	}
	if h[0] != 0x1f || h[1] != 0x8b || h[2] != 8 {
		return 0, nil, errors.New("logindex: not a gzip deflate archive")
	}
	n := int64(len(h))
	var table []byte
	if h[3]&flagExtra != 0 {
		var xlen [2]byte
		if _, err := io.ReadFull(r, xlen[:]); err != nil {
			return 0, nil, fmt.Errorf("logindex: read gzip extra: %w", err)
		}
		extra := make([]byte, binary.LittleEndian.Uint16(xlen[:]))
		if _, err := io.ReadFull(r, extra); err != nil {
			return 0, nil, fmt.Errorf("logindex: read gzip extra: %w", err)
		}
		n += 2 + int64(len(extra))
		table = blockTable(extra)
	}
	for _, f := range []byte{flagName, flagComment} {
		if h[3]&f != 0 {
			k, err := skipZeroTerminated(r)
			if err != nil {
				return 0, nil, fmt.Errorf("logindex: read gzip header: %w", err)
			}
			n += k
		}
	}
	if h[3]&flagHCRC != 0 {
		if _, err := io.ReadFull(r, h[:2]); err != nil {
			return 0, nil, fmt.Errorf("logindex: read gzip header: %w", err)
		}
		n += 2
	}
	blocks, err = parseBlockTable(table, n)
	if err != nil {
		return 0, nil, err
	}
	return n, blocks, nil
}

// blockTable returns the data of the RB subfield of a gzip extra field, or
// nil when there is none.
func blockTable(extra []byte) []byte {
	for len(extra) >= 4 {
		size := int(binary.LittleEndian.Uint16(extra[2:4]))
		if size > len(extra)-4 {
			return nil
		}
		if extra[0] == 'R' && extra[1] == 'B' {
			return extra[4 : 4+size]
		}
		extra = extra[4+size:]
	}
	return nil
}

func parseBlockTable(table []byte, start int64) ([]Block, error) {
	if len(table) < 2 || table[0] != 1 {
		return []Block{{Offset: start}}, nil
	}
	var blocks []Block
	off := start
	for p := 1; p < len(table); {
		comp, n1 := binary.Uvarint(table[p:])
		if n1 <= 0 {
			return nil, errors.New("logindex: malformed block table")
		}
		raw, n2 := binary.Uvarint(table[p+n1:])
		if n2 <= 0 || comp == 0 || comp > 1<<62 || raw > 1<<62 {
			return nil, errors.New("logindex: malformed block table")
		}
		p += n1 + n2
		blocks = append(blocks, Block{Offset: off, CompLen: int64(comp), RawLen: int64(raw), Seekable: true})
		off += int64(comp)
	}
	return blocks, nil
}

func skipZeroTerminated(r io.Reader) (int64, error) {
	var b [1]byte
	for n := int64(1); ; n++ {
		if _, err := io.ReadFull(r, b[:]); err != nil {
			return 0, err
		}
		if b[0] == 0 {
			return n, nil
		}
	}
}

// OpenBlock decompresses one block. r reads the archive from b.Offset, for
// example a ranged read of [Offset, Offset+CompLen). A Seekable block stops
// after RawLen bytes; the block of an archive without a table runs to the
// end of the deflate stream.
func OpenBlock(r io.Reader, b Block) io.Reader {
	fr := flate.NewReader(r)
	if !b.Seekable {
		return fr
	}
	return io.LimitReader(fr, b.RawLen)
}
