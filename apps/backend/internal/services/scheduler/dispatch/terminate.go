package dispatch

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/services/scheduler/terminalize"
)

// terminate is concurrencyBehavior=terminate for a pending row that found no
// free slot: the newer run replaces the older one. It asks the runner to stop
// the task's oldest active sibling on that runner (terminalize.RequestStop:
// stopping + the stop cmd, sized by the task's gracefulStop), unless one of
// them is already stopping, and parks the row like the queue behavior. The
// sibling's terminal releases the slot and rewinds the parked row
// (RewindQueuedByRunner), so it dispatches then; the stopping row's deadline
// and the row's own fallback are the worker's next wake, never a tight loop.
//
// Nothing of this task to stop (the runner's shared limit is full with other
// tasks' runs) leaves the row parked until a slot frees, as queue would.
func (d *Dispatcher) terminate(ctx context.Context, repo ExecutionRepo, orgID string, exec domain.Execution, task domain.Task, runner domain.Runner, now time.Time) (Decision, error) {
	sibling, err := repo.TerminateCandidateByRunnerTask(ctx, runner.ID, task.ID)
	switch {
	case errors.Is(err, core.ErrNotFound):
	case err != nil:
		return DecisionDeferQueue, fmt.Errorf("dispatch: terminate candidate: %w", err)
	case sibling.Status == domain.ExecutionStatusStopping:
		// A stop is already in flight; its terminal frees the slot.
	default:
		_, won, err := d.terminalizer.RequestStop(ctx, repo, orgID, sibling, task.GracefulStop, string(domain.EndReasonConcurrencyLimit))
		if err != nil {
			return DecisionDeferQueue, fmt.Errorf("dispatch: stop sibling: %w", err)
		}
		if won {
			d.logger.Info("concurrency terminate: stopping the oldest run for a new one",
				"orgId", orgID, "taskId", task.ID, "stoppedExecutionId", sibling.ID, "executionId", exec.ID)
		}
	}
	return d.parkQueued(ctx, repo, exec, now)
}

// parkQueued waits a pending row for a concurrency slot (queue, and terminate
// while its sibling stops): dispatch_after moves out by QueueFallback and
// queued_at marks it for RewindQueuedByRunner. Must NOT bump
// dispatch_attempts: a run legitimately waiting for a slot behind a
// long-running sibling would otherwise be reaped as abandoned after
// MaxAttempts cycles even though the runner is healthy. The reap counter is
// reserved for offline-runner deferrals.
func (d *Dispatcher) parkQueued(ctx context.Context, repo ExecutionRepo, exec domain.Execution, now time.Time) (Decision, error) {
	next := now.Add(QueueFallback)
	if err := repo.DeferQueuePending(ctx, exec.ID, next, now); err != nil {
		return DecisionDeferQueue, fmt.Errorf("dispatch: queue backoff: %w", err)
	}
	// One timeline entry per row: re-deferrals of an already-queued row (the
	// fallback lapsing, a rewind that lost the slot to a sibling) say nothing
	// new. No nextDispatchAt detail: it would only be the fallback, not when
	// the row actually dispatches.
	if exec.QueuedAt == nil {
		terminalize.RecordEvent(ctx, d.logger, repo, exec.ID, now, domain.ExecutionEventDeferredQueue, "")
	}
	return DecisionDeferQueue, nil
}
