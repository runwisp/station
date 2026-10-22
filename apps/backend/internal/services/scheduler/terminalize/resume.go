package terminalize

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
)

// RetryRepo is the surface SupersedeRetry writes through.
type RetryRepo interface {
	EventRepo
	FindPendingRetryChild(ctx context.Context, parentID string) (domain.Execution, error)
	MarkPendingTerminal(ctx context.Context, id string, status domain.ExecutionStatus, reason domain.EndReason, finishedAt, updatedAt time.Time) (int64, error)
}

// ResumeRepo is the surface Resume writes through.
type ResumeRepo interface {
	RetryRepo
	ResumeLostExecution(ctx context.Context, id, runnerID, connectionID string, updatedAt time.Time) (int64, error)
}

// SupersedeRetry skips the pending retry child of a run that turned out to be
// alive, with end_reason superseded, so the task never runs twice at once.
func (t *Terminalizer) SupersedeRetry(ctx context.Context, repo RetryRepo, orgID, executionID string, now time.Time) error {
	child, err := repo.FindPendingRetryChild(ctx, executionID)
	if err != nil {
		if errors.Is(err, core.ErrNotFound) {
			// No retry was spawned (retry-on-crash off, or budget spent).
			return nil
		}
		return fmt.Errorf("find retry child: %w", err)
	}
	rows, err := repo.MarkPendingTerminal(ctx, child.ID, domain.ExecutionStatusSkip, domain.EndReasonSuperseded, now, now)
	if err != nil {
		return fmt.Errorf("skip retry child %s: %w", child.ID, err)
	}
	if rows == 0 {
		// The child left pending between the lookup and the write (already
		// dispatched): too late to supersede it, and nothing to record.
		t.logger.Warn("terminalize: supersede lost the race; retry child already left pending",
			"orgId", orgID, "zombieExecutionId", executionID, "retryId", child.ID)
		return nil
	}
	RecordEvent(ctx, t.logger, repo, child.ID, now, domain.ExecutionEventTerminal,
		domain.EventDetail("status", string(domain.ExecutionStatusSkip),
			"endReason", string(domain.EndReasonSuperseded),
			"supersededBy", executionID))
	t.logger.Warn("terminalize: runner still has a run marked connection-lost; skipped its retry",
		"orgId", orgID, "zombieExecutionId", executionID, "skippedRetryId", child.ID)
	return nil
}

// Resume undoes the crashed/connection-lost guess on exec, whose runner
// reconnected over connectionID still running it: the row reads running
// again, takes back the concurrency slot the crash released, and a retry the
// crash spawned is skipped. The crash's alert and failure triggers already
// fired and are not undone. Returns false when exec no longer holds the guess.
func (t *Terminalizer) Resume(ctx context.Context, repo ResumeRepo, orgID string, exec domain.Execution, connectionID string) (bool, error) {
	now := t.clock.Now()
	rows, err := repo.ResumeLostExecution(ctx, exec.ID, exec.RunnerID, connectionID, now)
	if err != nil || rows == 0 {
		return false, err
	}
	RecordEvent(ctx, t.logger, repo, exec.ID, now, domain.ExecutionEventResumed,
		domain.EventDetail("connectionId", connectionID))
	if exec.TriggeredBy != domain.TriggerCodeService {
		// Limits 0: always claims. The run holds a slot whatever the limit
		// says, since it is running regardless.
		if _, err := t.concurrency.TryClaim(ctx, orgID, exec.RunnerID, exec.TaskID, 0, 0); err != nil {
			t.logger.Warn("terminalize: reclaim slot of resumed run", "orgId", orgID, "executionId", exec.ID, "err", err)
		}
	}
	if err := t.SupersedeRetry(ctx, repo, orgID, exec.ID, now); err != nil {
		t.logger.Warn("terminalize: supersede retry of resumed run", "orgId", orgID, "executionId", exec.ID, "err", err)
	}
	if t.publisher != nil {
		ev := msg.ExecutionUpdateEvent{OrgID: orgID, ExecutionID: exec.ID, Status: string(domain.ExecutionStatusRunning), StartedAt: exec.StartedAt, Reconciled: true}
		if err := t.publisher.Publish(ctx, msg.TopicExecutionUpdate(orgID, exec.ID), ev); err != nil {
			t.logger.Warn("terminalize: publish resumed update", "orgId", orgID, "executionId", exec.ID, "err", err)
		}
	}
	return true, nil
}
