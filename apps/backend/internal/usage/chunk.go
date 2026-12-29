// Package usage reads the CPU and memory history daemons measure: the chunk
// format of the daemon protocol ("Usage series" in its spec) and the grid the
// machine charts draw. It does no IO.
package usage

import (
	"encoding/binary"
	"errors"
	"fmt"
	"time"
)

// Chunk is a run of equally long buckets:
//
//	[0x02 version][interval_ms uvarint][cores uvarint]
//	then per bucket [CPU delta zigzag varint][memory delta zigzag varint]
//
// CPU is in 0.1% of one core, memory in KiB. Both are the difference from the
// bucket before, from 0 for the first.
type Chunk struct {
	StartAt int64 // Unix ms
	Data    []byte
}

// Point is one bucket. CPUPercent is a share of the whole machine.
type Point struct {
	StartAt     int64
	EndAt       int64
	CPUPercent  float64
	MemoryBytes int64
}

const chunkVersion = 2

// Bounds that keep the arithmetic on a daemon's numbers from overflowing, far
// above any real machine.
const (
	maxInterval = 24 * time.Hour
	maxCores    = 1 << 16
	maxMemory   = 1 << 50 // KiB
	maxCPU      = maxCores * 1000
)

var errMalformed = errors.New("usage: malformed chunk")

// header splits data into its bucket length, core count and buckets.
func header(data []byte) (interval time.Duration, cores uint64, buckets []byte, err error) {
	if len(data) == 0 {
		return 0, 0, nil, errMalformed
	}
	if data[0] != chunkVersion {
		return 0, 0, nil, fmt.Errorf("usage: unknown chunk version %d", data[0])
	}
	ms, n := binary.Uvarint(data[1:])
	if n <= 0 || ms == 0 || ms > uint64(maxInterval.Milliseconds()) {
		return 0, 0, nil, errMalformed
	}
	cores, m := binary.Uvarint(data[1+n:])
	if m <= 0 || cores == 0 || cores > maxCores {
		return 0, 0, nil, errMalformed
	}
	return time.Duration(ms) * time.Millisecond, cores, data[1+n+m:], nil
}

// Interval is how long the buckets of data are.
func Interval(data []byte) (time.Duration, error) {
	interval, _, _, err := header(data)
	return interval, err
}

// Decode returns c's buckets, oldest first.
func Decode(c Chunk) ([]Point, error) {
	interval, cores, rest, err := header(c.Data)
	if err != nil {
		return nil, err
	}
	points := make([]Point, 0, len(rest)/2)
	var cpu, memory int64
	at := c.StartAt
	for len(rest) > 0 {
		dCPU, n := binary.Varint(rest)
		if n <= 0 {
			return nil, errMalformed
		}
		dMemory, m := binary.Varint(rest[n:])
		if m <= 0 {
			return nil, errMalformed
		}
		rest = rest[n+m:]
		cpu, memory = cpu+dCPU, memory+dMemory
		if cpu < 0 || cpu > maxCPU || memory < 0 || memory > maxMemory {
			return nil, errMalformed
		}
		end := at + interval.Milliseconds()
		points = append(points, Point{StartAt: at, EndAt: end, CPUPercent: float64(cpu) / 10 / float64(cores), MemoryBytes: memory * 1024})
		at = end
	}
	return points, nil
}

// Downsample merges neighbouring points until each covers about 1/n of the
// whole: CPU averaged, memory the highest. It never merges across a gap, so the
// result can hold up to about 2n points plus one per gap.
func Downsample(points []Point, n int) []Point {
	if len(points) <= n {
		return points
	}
	width := (points[len(points)-1].EndAt - points[0].StartAt) / int64(n)
	out := []Point{points[0]}
	for _, p := range points[1:] {
		last := &out[len(out)-1]
		if p.StartAt != last.EndAt || p.EndAt-last.StartAt > width {
			out = append(out, p)
			continue
		}
		a, b := float64(last.EndAt-last.StartAt), float64(p.EndAt-p.StartAt)
		last.CPUPercent = (last.CPUPercent*a + p.CPUPercent*b) / (a + b)
		last.EndAt = p.EndAt
		last.MemoryBytes = max(last.MemoryBytes, p.MemoryBytes)
	}
	return out
}
