package usage

import (
	"bytes"
	"cmp"
	"compress/zlib"
	"encoding/json"
	"maps"
	"slices"
	"time"
)

// Keys of a Block's series: the whole machine, RunWisp itself, what was folded
// together (Fold), and the prefixes of a task's: one the station gave the
// daemon, by its id, and one of the daemon's own, by name.
const (
	Host     = "host"
	RunWisp  = "runwisp"
	Other    = "other"
	TaskID   = "id:"
	TaskName = "name:"
)

// Block is what one daemon measured over consecutive cells (minutes, hours or
// days, whoever holds it knows). A list has a value per cell; the cells past its
// end are 0.
type Block struct {
	Seconds     List            `json:"s"`           // measured
	CoreSeconds List            `json:"c"`           // cores x Seconds
	MemoryTotal List            `json:"t,omitempty"` // the machine's memory x Seconds, in KiB s
	Series      map[string]*Use `json:"x"`
}

// Use is what one series used.
type Use struct {
	CPU    List `json:"c,omitempty"` // ms
	Memory List `json:"m,omitempty"` // KiB s
	Peak   List `json:"p,omitempty"` // KiB
	Runs   List `json:"r,omitempty"` // that ended
}

// List grows as cells are set.
type List []int64

// At is the value of cell i.
func (l List) At(i int) int64 {
	if i >= len(l) {
		return 0
	}
	return l[i]
}

// Sum adds up every cell.
func (l List) Sum() (n int64) {
	for _, v := range l {
		n += v
	}
	return n
}

func (l *List) cell(i int) *int64 {
	for len(*l) <= i {
		*l = append(*l, 0)
	}
	return &(*l)[i]
}

func (l *List) add(from List, at func(int) int) {
	for i, v := range from {
		if to := at(i); v != 0 && to >= 0 {
			*l.cell(to) += v
		}
	}
}

func (l *List) highest(from List, at func(int) int) {
	for i, v := range from {
		if to := at(i); v != 0 && to >= 0 {
			c := l.cell(to)
			*c = max(*c, v)
		}
	}
}

// Add adds from's cells to b's. at says which cell of b one of from's belongs
// to, negative for none.
func (b *Block) Add(from Block, at func(int) int) {
	b.Seconds.add(from.Seconds, at)
	b.CoreSeconds.add(from.CoreSeconds, at)
	b.MemoryTotal.add(from.MemoryTotal, at)
	for key, u := range from.Series {
		b.Use(key).Add(*u, at)
	}
}

// Use is the series key, added when b doesn't have it.
func (b *Block) Use(key string) *Use {
	if b.Series == nil {
		b.Series = map[string]*Use{}
	}
	u := b.Series[key]
	if u == nil {
		u = &Use{}
		b.Series[key] = u
	}
	return u
}

// Add adds from's cells to u's, see Block.Add. The peak is the higher one.
func (u *Use) Add(from Use, at func(int) int) {
	u.CPU.add(from.CPU, at)
	u.Memory.add(from.Memory, at)
	u.Runs.add(from.Runs, at)
	u.Peak.highest(from.Peak, at)
}

// Fold leaves n series at most, the smallest ones summed as Other.
func (b *Block) Fold(n int) {
	if len(b.Series) <= n {
		return
	}
	// 1 GiB held counts as much as one core kept busy.
	size := func(key string) int64 {
		switch key {
		case Other: // always last: it isn't folded
			return -1
		case Host, RunWisp:
			return 1 << 62
		}
		u := b.Series[key]
		return u.CPU.Sum()/1000 + u.Memory.Sum()>>20
	}
	keys := slices.SortedFunc(maps.Keys(b.Series), func(x, y string) int {
		return cmp.Or(cmp.Compare(size(y), size(x)), cmp.Compare(x, y))
	})
	for _, key := range keys[n-1:] {
		if key != Other {
			b.Use(Other).Add(*b.Series[key], func(i int) int { return i })
			delete(b.Series, key)
		}
	}
}

// Encode packs b for storage. Values keep 3 significant digits, so they
// compress to about a third.
func (b Block) Encode() ([]byte, error) {
	out := Block{Seconds: b.Seconds, CoreSeconds: b.CoreSeconds, MemoryTotal: rounded(b.MemoryTotal), Series: map[string]*Use{}}
	for key, u := range b.Series {
		u := &Use{CPU: rounded(u.CPU), Memory: rounded(u.Memory), Peak: rounded(u.Peak), Runs: trimmed(u.Runs)}
		if len(u.CPU)+len(u.Memory)+len(u.Peak)+len(u.Runs) > 0 {
			out.Series[key] = u
		}
	}
	var buf bytes.Buffer
	z, err := zlib.NewWriterLevel(&buf, zlib.BestCompression)
	if err != nil {
		return nil, err
	}
	if err := json.NewEncoder(z).Encode(out); err != nil {
		return nil, err
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// DecodeBlock reads what Encode wrote.
func DecodeBlock(data []byte) (Block, error) {
	var b Block
	z, err := zlib.NewReader(bytes.NewReader(data))
	if err != nil {
		return b, err
	}
	err = json.NewDecoder(z).Decode(&b)
	return b, err
}

func rounded(l List) List {
	out := slices.Clone(trimmed(l))
	for i, v := range out {
		unit := int64(1)
		for v/unit >= 1000 {
			unit *= 10
		}
		out[i] = (v + unit/2) / unit * unit
	}
	return out
}

func trimmed(l List) List {
	for len(l) > 0 && l[len(l)-1] == 0 {
		l = l[:len(l)-1]
	}
	return l
}

// Minutes is the most cells a daemon's report has.
const Minutes = 10

// Totals is a length the totals are kept at: rows of Bucket long cells.
type Totals struct {
	Bucket time.Duration
	// Keep is how long the rows are kept, at least.
	Keep time.Duration
}

const day = 24 * time.Hour

// Hourly has a row per UTC day, Daily one per UTC month.
var (
	Hourly = Totals{Bucket: time.Hour, Keep: 396 * day}
	Daily  = Totals{Bucket: day, Keep: 396 * day}
)

// Row is when the row at is in starts, and MaxRow how long one can be.
func (t Totals) Row(at time.Time) time.Time {
	at = at.UTC()
	if t.Bucket == day {
		return time.Date(at.Year(), at.Month(), 1, 0, 0, 0, 0, time.UTC)
	}
	return at.Truncate(day)
}

// MaxRow is how long a row can be.
func (t Totals) MaxRow() time.Duration {
	if t.Bucket == day {
		return 31 * day
	}
	return day
}
