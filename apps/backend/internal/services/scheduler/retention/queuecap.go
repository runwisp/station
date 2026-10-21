package retention

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"log/slog"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/services/scheduler/notifydelivery"
	"github.com/runwisp/station-backend/internal/services/scheduler/terminalize"
)

// QueueCapRepo is the execution surface the queue cap reads and writes.
type QueueCapRepo interface {
	CountPendingByRunnerTask(ctx context.Context, runnerID, taskID string) (int, error)
	OldestPendingByRunnerTask(ctx context.Context, runnerID, taskID string) (domain.Execution, error)
	MarkPendingTerminal(ctx context.Context, id string, status domain.ExecutionStatus, reason domain.EndReason, finishedAt, updatedAt time.Time) (int64, error)
	terminalize.EventRepo
}

// InsertCapped is Insert behind the task's maxQueueSize, for the paths that
// create a run from outside the task's own lifecycle: a cron fire, a manual
// enqueue and a trigger chain. Retries and fan-out siblings use Insert: they
// continue a run that was already admitted. inserted=false means the cap
// dropped the new row (nothing was written). A task with no maxQueueSize is
// uncapped.
func (i *Inserter) InsertCapped(ctx context.Context, exec domain.Execution, task domain.Task) (domain.Execution, bool, error) {
	// Count and insert under one lock, or a cron fire and a manual enqueue
	// racing on the same task could both see room and overshoot the cap.
	mu := capLock(i.orgID, task.ID)
	mu.Lock()
	defer mu.Unlock()
	ok, err := applyQueueCap(ctx, i.repo, i.queueFull, i.logger, i.orgID, task, i.clock.Now())
	if err != nil || !ok {
		return domain.Execution{}, false, err
	}
	inserted, err := i.Insert(ctx, exec, task)
	return inserted, err == nil, err
}

// DefaultMaxQueueSize caps the pending runs per (runner, task) of a task that
// doesn't set maxQueueSize. Applied here rather than stored, so every creation
// path (API, runwisp.toml sync) and every row written before it get it: the
// API and the sync write NULL for an unset field, never the column default.
// Without a cap an every-minute task behind an offline runner piles up a run a
// minute.
const DefaultMaxQueueSize = 1

// capLocks serialize InsertCapped per (org, task). Striped so memory stays
// bounded; two tasks sharing a stripe only wait out each other's insert.
// ponytail: in-process locks, enough for the single Station process; a
// multi-instance Station would need a Postgres advisory lock here instead.
var capLocks [64]sync.Mutex

func capLock(orgID, taskID string) *sync.Mutex {
	h := fnv.New32a()
	_, _ = h.Write([]byte(orgID))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(taskID))
	return &capLocks[h.Sum32()%uint32(len(capLocks))]
}

