package domain

import "time"

// RunUsageChunk is one numbered chunk of a run's history.
type RunUsageChunk struct {
	Chunk   int
	StartAt int64 // Unix ms
	Data    []byte
}

// UsageRow is a stored usage.Block. BucketHours is how long its cells are, 0 for
// minutes.
type UsageRow struct {
	RunnerID    string
	BucketHours int
	StartAt     int64 // Unix ms
	Data        []byte
}

// UsageFilter picks the rows with something in [From, To) (Unix ms) of
// RunnerIDs (nil: every runner). BucketHours 0 is the minutes, otherwise the
// totals of that length, with the minutes they don't have yet.
type UsageFilter struct {
	RunnerIDs   []string
	BucketHours int
	From, To    int64
	// MaxRow is how long one of the totals' rows can be.
	MaxRow time.Duration
}

// UsageDaemon is a daemon install whose minutes before RolledUntil (Unix ms)
// are in the totals.
type UsageDaemon struct {
	RunnerID, Fingerprint string
	RolledUntil           int64
}

// RunUseSort orders runs by what they used.
type RunUseSort string

// The orders, each the highest first.
const (
	RunUseByCPU    RunUseSort = "cpu"
	RunUseByMemory RunUseSort = "memory"
	RunUseByPeak   RunUseSort = "peak"
	RunUseByLatest RunUseSort = "latest"
)

// RunUseFilter picks finished, measured runs created since Since.
type RunUseFilter struct {
	RunnerID string
	TaskIDs  []string // empty: every task
	Scope    *TaskScope
	Since    time.Time
	Sort     RunUseSort
	Limit    int
	// Newest is how many of the latest runs are looked at.
	Newest int
}

// RunUse is what one run used, next to its task's median.
type RunUse struct {
	ID, TaskID, TaskName, RunnerID string
	Number                         int64
	Status                         ExecutionStatus
	StartedAt, FinishedAt          *time.Time
	Use, Usual                     RunUseFigures
}

// RunUseFigures is CPU time (ms), memory x time (KiB s) and peak memory (bytes).
type RunUseFigures struct{ CPUMs, MemoryKiBSeconds, PeakMemoryBytes int64 }
