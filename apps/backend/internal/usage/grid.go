package usage

import (
	"slices"
	"time"
)

// Grid adds blocks up into the cells of a chart.
type Grid struct {
	// Edges (Unix ms): cell i goes from Edges[i] to Edges[i+1].
	Edges []int64
	// Runners is what each runner used, in the grid's cells.
	Runners map[string]*Block
}

// NewGrid returns an empty Grid.
func NewGrid(edges []int64) *Grid { return &Grid{Edges: edges, Runners: map[string]*Block{}} }

// Fill adds a block of a runner whose cells are cell long, the first one the
// cell start (Unix ms) is in. One that crosses an edge counts where its middle is.
func (g *Grid) Fill(runner string, start int64, cell time.Duration, b Block) {
	ms := cell.Milliseconds()
	middle := start - start%ms + ms/2
	to := g.Runners[runner]
	if to == nil {
		to = &Block{}
		g.Runners[runner] = to
	}
	at := make(Cells, b.Len())
	for i := range at {
		n, exact := slices.BinarySearch(g.Edges, middle+int64(i)*ms)
		if !exact {
			n--
		}
		if n >= len(g.Edges)-1 {
			n = -1
		}
		at[i] = n
	}
	to.Add(b, at)
}

// Range is how much a chart shows. Days before the current one it is part of.
type Range int

// The ranges, in hours.
const (
	Hour    Range = 1
	Day     Range = 24
	Week    Range = 7 * 24
	Month   Range = 30 * 24
	Quarter Range = 90 * 24
	Year    Range = 365 * 24
)

// Span is how long r is.
func (r Range) Span() time.Duration { return time.Duration(r) * time.Hour }

// Edges cuts the range that ends at now into cells: minutes for an hour,
// quarters for a day (hours when coarse), then a quarter of a day, days and
// weeks in loc. The last cell is the one now is in.
func (r Range) Edges(now time.Time, loc *time.Location, coarse bool) []int64 {
	step, n := time.Duration(0), 0
	switch {
	case r <= Hour:
		step, n = time.Minute, 60
	case r <= Day && !coarse:
		step, n = 15*time.Minute, 96
	case r <= Day:
		step, n = time.Hour, 24
	}
	if n > 0 {
		last := now.Truncate(step)
		out := make([]int64, 0, n+1)
		for i := range n + 1 {
			out = append(out, last.Add(time.Duration(i+1-n)*step).UnixMilli())
		}
		return out
	}
	now = now.In(loc)
	// Unit u after the one the range ends in.
	at := func(days, hours int) int64 {
		return time.Date(now.Year(), now.Month(), now.Day()+days, hours, 0, 0, 0, loc).UnixMilli()
	}
	var out []int64
	switch {
	case r <= Week:
		for i := -27; i <= 1; i++ {
			out = append(out, at(0, (now.Hour()/6+i)*6))
		}
	case r <= Quarter:
		for i := 1 - int(r)/24; i <= 1; i++ {
			out = append(out, at(i, 0))
		}
	default:
		monday := -(int(now.Weekday()) + 6) % 7
		for i := -52; i <= 1; i++ {
			out = append(out, at(monday+7*i, 0))
		}
	}
	return out
}
