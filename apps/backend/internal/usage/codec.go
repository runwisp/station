package usage

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"errors"
	"io"
	"slices"
	"sync"

	"github.com/oklog/ulid/v2"
)

// A stored Block is, deflated:
//
//	version, cells
//	Seconds, CoreSeconds, MemoryTotal: a value per cell
//	per series: its key, a bit per cell it has something in, and for those cells
//	CPU, Memory, Peak and Runs
//
// All numbers are uvarints. CPU, Memory and Peak keep 3 significant digits (see
// round3).
const (
	blockVersion = 1
	// maxBlockCells is how many cells a block can have.
	maxBlockCells = 64
	// maxBlockBytes bounds an inflated block. The most series there can be, with the
	// longest names, take a third of it.
	maxBlockBytes = 4 << 20
	// keyULID is the key of a task the station named, as 16 bytes. Any other is its
	// length + 1 and its text.
	keyULID = 0
)

var errBlock = errors.New("usage: not a stored block")

// round3 returns v with 3 significant digits as one small number, and value
// undoes it.
func round3(v int64) uint64 {
	unit, e := int64(1), uint64(0)
	for (v+unit/2)/unit >= 1000 { // so 9996 is 100 x 100, not 1000 x 10
		unit, e = unit*10, e+1
	}
	return e*1000 + uint64((v+unit/2)/unit)
}

func value(code uint64) int64 {
	v := int64(code % 1000)
	for range min(code/1000, 15) {
		v *= 10
	}
	return v
}

// Rounded is l as it would be stored.
func Rounded(l List) List {
	out := slices.Clone(l)
	for i, v := range out {
		out[i] = value(round3(v))
	}
	return out
}

var (
	deflaters = sync.Pool{New: func() any {
		w, _ := flate.NewWriter(nil, flate.BestCompression) // fails for a bad level only
		return w
	}}
	inflaters = sync.Pool{New: func() any { return flate.NewReader(bytes.NewReader(nil)) }}
)

// Encode packs b for storage.
func (b Block) Encode() ([]byte, error) {
	n := b.Len()
	if n > maxBlockCells {
		return nil, errors.New("usage: too many cells to store")
	}
	out := []byte{blockVersion, byte(n)}
	for i := range n {
		out = binary.AppendUvarint(out, uint64(b.Seconds.At(i)))
	}
	for i := range n {
		out = binary.AppendUvarint(out, uint64(b.CoreSeconds.At(i)))
	}
	for i := range n {
		out = binary.AppendUvarint(out, uint64(b.MemoryTotal.At(i)))
	}
	for key, u := range b.Series {
		var used uint64
		for i := range n {
			if u.CPU.At(i)|u.Memory.At(i)|u.Peak.At(i)|u.Runs.At(i) != 0 {
				used |= 1 << i
			}
		}
		if used == 0 {
			continue
		}
		out = binary.AppendUvarint(appendKey(out, key), used)
		for i := range n {
			if used>>i&1 == 1 {
				out = binary.AppendUvarint(out, round3(u.CPU.At(i)))
				out = binary.AppendUvarint(out, round3(u.Memory.At(i)))
				out = binary.AppendUvarint(out, round3(u.Peak.At(i)))
				out = binary.AppendUvarint(out, uint64(u.Runs.At(i)))
			}
		}
	}
	var buf bytes.Buffer
	z := deflaters.Get().(*flate.Writer)
	defer deflaters.Put(z)
	z.Reset(&buf)
	if _, err := z.Write(out); err != nil {
		return nil, err
	}
	err := z.Close()
	return buf.Bytes(), err
}

func appendKey(out []byte, key string) []byte {
	if len(key) == len(TaskID)+ulid.EncodedSize && key[:len(TaskID)] == TaskID {
		// Only if it reads back the same.
		if id, err := ulid.ParseStrict(key[len(TaskID):]); err == nil && id.String() == key[len(TaskID):] {
			return append(append(out, keyULID), id[:]...)
		}
	}
	return append(binary.AppendUvarint(out, uint64(len(key))+1), key...)
}

// DecodeBlock reads what Encode wrote.
func DecodeBlock(data []byte) (Block, error) {
	z := inflaters.Get().(io.ReadCloser)
	defer inflaters.Put(z)
	if err := z.(flate.Resetter).Reset(bytes.NewReader(data), nil); err != nil {
		return Block{}, err
	}
	raw := bytes.NewBuffer(make([]byte, 0, 2*len(data)+bytes.MinRead))
	if n, err := raw.ReadFrom(io.LimitReader(z, maxBlockBytes)); err != nil || n == maxBlockBytes {
		return Block{}, errors.Join(errBlock, err)
	}
	r := blockReader{data: raw.Bytes()}
	if r.uvarint() != blockVersion {
		return Block{}, errBlock
	}
	n := int(r.uvarint())
	if r.bad || n > maxBlockCells {
		return Block{}, errBlock
	}
	b := Block{Seconds: make(List, n), CoreSeconds: make(List, n), MemoryTotal: make(List, n), Series: map[string]*Use{}}
	for i := range n {
		b.Seconds[i] = int64(r.uvarint())
	}
	for i := range n {
		b.CoreSeconds[i] = int64(r.uvarint())
	}
	for i := range n {
		b.MemoryTotal[i] = int64(r.uvarint())
	}
	for len(r.data) > 0 && !r.bad {
		key, used := r.key(), r.uvarint()
		if used>>n != 0 {
			return Block{}, errBlock
		}
		cells := make(List, 4*n)
		u := &Use{CPU: cells[:n:n], Memory: cells[n : 2*n : 2*n], Peak: cells[2*n : 3*n : 3*n], Runs: cells[3*n:]}
		for i := range n {
			if used>>i&1 == 1 {
				u.CPU[i], u.Memory[i], u.Peak[i], u.Runs[i] = value(r.uvarint()), value(r.uvarint()), value(r.uvarint()), int64(r.uvarint())
			}
		}
		b.Series[key] = u
	}
	if r.bad {
		return Block{}, errBlock
	}
	return b, nil
}

// blockReader reads an inflated block. Once something is missing, bad is set and
// everything reads as 0.
type blockReader struct {
	data []byte
	bad  bool
}

func (r *blockReader) uvarint() uint64 {
	v, n := binary.Uvarint(r.data)
	if n <= 0 {
		r.data, r.bad = nil, true
		return 0
	}
	r.data = r.data[n:]
	return v
}

func (r *blockReader) bytes(n uint64) []byte {
	if n > uint64(len(r.data)) {
		r.data, r.bad = nil, true
		return nil
	}
	b := r.data[:n]
	r.data = r.data[n:]
	return b
}

func (r *blockReader) key() string {
	n := r.uvarint()
	if n != keyULID {
		return string(r.bytes(n - 1))
	}
	var id ulid.ULID
	copy(id[:], r.bytes(uint64(len(id))))
	return TaskID + id.String()
}
