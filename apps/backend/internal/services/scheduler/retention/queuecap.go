package retention

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"math"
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
	QueueCounts(ctx context.Context, runnerID, taskID string) (domain.QueueCounts, error)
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
	inserted, evicted, ok, err := i.insertCapped(ctx, exec, task)
	// Outside the lock: what the ended run triggers is itself a capped insert.
	if evicted != nil && i.OnSkipped != nil {
		i.OnSkipped(ctx, *evicted)
	}
	return inserted, ok, err
}

func (i *Inserter) insertCapped(ctx context.Context, exec domain.Execution, task domain.Task) (inserted domain.Execution, evicted *domain.Execution, ok bool, err error) {
	// Count and insert under one lock, or a cron fire and a manual enqueue
	// racing on the same task could both see room and overshoot the cap.
	mu := capLock(i.orgID, task.ID)
	mu.Lock()
	defer mu.Unlock()
	ok, evicted, err = i.applyQueueCap(ctx, task, i.clock.Now())
	if err != nil || !ok {
		return domain.Execution{}, evicted, false, err
	}
	inserted, err = i.Insert(ctx, exec, task)
	return inserted, evicted, err == nil, err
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

// applyQueueCap enforces task.maxQueueSize at execution-creation time per
// ARCHITECTURE.md's offline-runner section. Only runs that have to wait count:
// a pending run a free slot will take in a moment is about to start, not
// queued, so runs arriving together on an idle runner all go in. When the
// pending queue for (runner, task) is at capacity:
//
//   - skip:      drop the new row.
//   - terminate: cancel the oldest pending row; the new one is inserted.
//   - queue:     drop the new one, keep the existing queue (default).
//
// Dropping the new execution raises run.queue_full through alert (nil-safe).
// Returns false when the caller must NOT insert the new execution, and the
// pending run it ended to make room, if any. A task with no maxQueueSize (nil)
// gets DefaultMaxQueueSize; 0 or less is uncapped.
func (i *Inserter) applyQueueCap(ctx context.Context, task domain.Task, now time.Time) (ok bool, evicted *domain.Execution, err error) {
	execs, alert, logger, orgID := i.repo, i.queueFull, i.logger, i.orgID
	maxQueue := DefaultMaxQueueSize
	if task.MaxQueueSize != nil {
		maxQueue = *task.MaxQueueSize
	}
	if maxQueue <= 0 {
		return true, nil, nil
	}
	counts, err := execs.QueueCounts(ctx, task.RunnerID, task.ID)
	if err != nil {
		return false, nil, fmt.Errorf("queue counts: %w", err)
	}
	free := 0
	if i.online == nil || i.online(orgID, task.RunnerID) {
		free = freeSlots(task, counts)
	}
	if counts.Waiting-free < maxQueue {
		alert.accepted(orgID, task.ID)
		return true, nil, nil
	}
	switch task.ConcurrencyBehavior {
	case domain.ConcurrencyBehaviorSkip:
		alert.dropped(ctx, orgID, task, maxQueue, now)
		return false, nil, nil
	case domain.ConcurrencyBehaviorTerminate:
		oldest, err := execs.OldestPendingByRunnerTask(ctx, task.RunnerID, task.ID)
		if err != nil && !errors.Is(err, core.ErrNotFound) {
			return false, nil, fmt.Errorf("oldest pending: %w", err)
		}
		if oldest.ID != "" {
			reason := domain.EndReasonQueueLimit
			// rows == 0 means a dispatch claimed the row meanwhile, which
			// already freed its place in the queue; it must run, not be ended
			// while it holds a concurrency slot.
			rows, err := execs.MarkPendingTerminal(ctx, oldest.ID, domain.ExecutionStatusSkip, reason, now, now)
			if err != nil {
				logger.Warn("queue cap: skip oldest", "executionId", oldest.ID, "err", err)
			} else if rows == 1 {
				oldest.Status, oldest.EndReason = domain.ExecutionStatusSkip, &reason
				evicted = &oldest
				// Same timeline entry and alert as a concurrency skip.
				terminalize.RecordEvent(ctx, logger, execs, oldest.ID, now, domain.ExecutionEventSkipped,
					domain.EventDetail("endReason", string(reason)))
				alert.raise(ctx, orgID, task, now, fmt.Sprintf(
					"The oldest queued run was skipped to make room for a newer one: runner %s already has %d queued runs of this task, its max queue size. Further skips stay silent until the queue has room again.",
					task.RunnerID, maxQueue))
			}
		}
		return true, evicted, nil
	default:
		// queue: the backlog is already at capacity. Drop the new row so an
		// offline runner accumulates at most maxQueueSize pendings per task.
		logger.Debug("queue cap: dropping new execution",
			"orgId", orgID, "taskId", task.ID, "runnerId", task.RunnerID,
			"waiting", counts.Waiting, "maxQueueSize", maxQueue)
		alert.dropped(ctx, orgID, task, maxQueue, now)
		return false, nil, nil
	}
}

// freeSlots is how many of an online runner's pending runs of task start on
// the next scheduler pass: the room left under the task's and the runner's
// concurrency limits, math.MaxInt32 with neither set.
// ponytail: other tasks' pending runs may take the runner's room first, which
// then leaves a few runs more than the cap waiting.
func freeSlots(task domain.Task, n domain.QueueCounts) int {
	free := math.MaxInt32
	if l := task.ConcurrencyLimit; l != nil && *l > 0 {
		free = min(free, *l-n.TaskActive)
	}
	if n.RunnerLimit > 0 {
		free = min(free, n.RunnerLimit-n.RunnerActive)
	}
	return max(free, 0)
}

// queueFullFlagTTL re-raises run.queue_full for a queue that stays full this
// long (a runner offline for days): one reminder a day instead of silence.
const queueFullFlagTTL = 24 * time.Hour

// QueueFullAlert raises run.queue_full once per full-queue episode. The first
// drop claims a per-task flag and raises; later drops stay silent until the
// queue has room again (an execution is accepted under the cap), which clears
// the flag. Without it a capped backlog behind an offline runner would alert on
// every cron tick. ClaimSent/ClearSent are atomic test-and-set, so a cycle and
// the enqueue consumer racing on the same full queue raise once.
type QueueFullAlert struct {
	Raise func(context.Context, msg.NotificationRaisedEvent)
	Flags *memstate.NotifyDedup
}

// accepted ends the task's full-queue episode, if any.
func (a *QueueFullAlert) accepted(orgID, taskID string) {
	if a == nil {
		return
	}
	a.Flags.ClearSent(notifydelivery.QueueFullKey(orgID, taskID))
}

// dropped raises run.queue_full for a new execution the cap dropped. There is
// no execution row (it was never inserted), so the event is keyed by task.
func (a *QueueFullAlert) dropped(ctx context.Context, orgID string, task domain.Task, maxQueue int, now time.Time) {
	a.raise(ctx, orgID, task, now, fmt.Sprintf(
		"A new run was dropped: runner %s already has %d queued runs of this task, its max queue size. Further drops stay silent until the queue has room again.",
		task.RunnerID, maxQueue))
}

// raise raises run.queue_full unless this episode already did.
func (a *QueueFullAlert) raise(ctx context.Context, orgID string, task domain.Task, now time.Time, detail string) {
	if a == nil {
		return
	}
	if !a.Flags.ClaimSent(notifydelivery.QueueFullKey(orgID, task.ID), queueFullFlagTTL) {
		return
	}
	a.Raise(ctx, msg.NotificationRaisedEvent{
		OrgID:      orgID,
		TaskID:     task.ID,
		TaskName:   task.Name,
		RunnerID:   task.RunnerID,
		Kind:       string(domain.KindRunQueueFull),
		EndReason:  string(domain.EndReasonQueueLimit),
		Detail:     detail,
		OccurredAt: now.UnixMilli(),
	})
}
