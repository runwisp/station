package usage

import (
	"cmp"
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
	Seconds     List // measured
	CoreSeconds List // cores x Seconds
	MemoryTotal List // the machine's memory x Seconds, in KiB s
	Series      map[string]*Use
}

// Use is what one series used.
type Use struct {
	CPU    List // ms
	Memory List // KiB s
	Peak   List // KiB
	Runs   List // that ended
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
	if n := i + 1 - len(*l); n > 0 {
		*l = append(*l, make(List, n)...)
	}
	return &(*l)[i]
}

// Cells says which cell of a list each cell of another belongs to, negative for
// none. nil: the same one.
type Cells []int

func (c Cells) of(i int) int {
	if c == nil {
		return i
	}
	return c[i]
}

func (l *List) add(from List, at Cells) {
	for i, v := range from {
		if to := at.of(i); v != 0 && to >= 0 {
			*l.cell(to) += v
		}
	}
}

func (l *List) highest(from List, at Cells) {
	for i, v := range from {
		if to := at.of(i); v != 0 && to >= 0 {
			c := l.cell(to)
			*c = max(*c, v)
		}
	}
}

// Len is how many cells b has.
func (b *Block) Len() int {
	n := max(len(b.Seconds), len(b.CoreSeconds), len(b.MemoryTotal))
	for _, u := range b.Series {
		n = max(n, len(u.CPU), len(u.Memory), len(u.Peak), len(u.Runs))
	}
	return n
}

// Add adds from's cells to the cells of b that at says.
func (b *Block) Add(from Block, at Cells) {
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
func (u *Use) Add(from Use, at Cells) {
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
			b.Use(Other).Add(*b.Series[key], nil)
			delete(b.Series, key)
		}
	}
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
