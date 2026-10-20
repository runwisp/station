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
