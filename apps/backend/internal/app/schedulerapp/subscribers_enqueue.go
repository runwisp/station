package schedulerapp

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/runwisp/station-backend/internal/platform/ptr"

	"github.com/oklog/ulid/v2"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/platform/wire"
	"github.com/runwisp/station-backend/internal/services/scheduler/orgrepos"
	"github.com/runwisp/station-backend/internal/services/scheduler/terminalize"
	"github.com/runwisp/station-backend/internal/services/scheduler/worker"
)

// subscribeEnqueue listens for cmd.execution.enqueue.> on the dispatch
// queue, inserts a pending row in the org DB, and bumps the wake. nudge
// (nil-safe) wakes the worker so the fresh pending dispatches immediately.
func subscribeEnqueue(ctx context.Context, consumers core.QueueConsumerFactory, repos *orgrepos.Factory, wake *memstate.WakeIndex, nudge func(), clock timex.Clock, logger *slog.Logger) error {
	return consume(ctx, consumers, "enqueue", core.QueueConsumerConfig{
		Consumer:    msg.ConsumerScheduler,
		FilterTopic: msg.TopicFilterCmdExecutionEnqueue,
		Batch:       8,
		MaxDeliver:  5,
		AckWait:     30 * time.Second,
	}, logger, func(c context.Context, m core.InboundMessage) error {
		return handleEnqueue(c, m.Data, repos, wake, nudge, clock, logger)
	})
}

// handleEnqueue takes the raw payload + the worker.RepoFactory interface
// (rather than a bus message + *orgrepos.Factory) so tests can drive it
// without a queue or a real org DB.
func handleEnqueue(ctx context.Context, data []byte, repos worker.RepoFactory, wake *memstate.WakeIndex, nudge func(), clock timex.Clock, logger *slog.Logger) error {
	var cmd msg.ExecutionEnqueueCmd
	if err := wire.Decode(data, &cmd); err != nil {
		logger.Warn("enqueue: malformed payload", "err", err)
		// Ack-and-drop bad payloads; redelivery won't fix them.
		return nil
	}
	bundle, closeFn, err := repos.Open(ctx, cmd.OrgID)
	if err != nil {
		return fmt.Errorf("open org db: %w", err)
	}
	defer closeFn()

	// Dedup redeliveries: the API mints ExecutionID, so a lost ack
	// re-delivers a cmd whose row already exists. Drop it before the queue-cap
	// check (a redelivery must never skip/terminate sibling pendings, or
	// itself). A cmd without an ExecutionID can't be deduped: each delivery
	// inserts a row under a fresh ULID.
	if cmd.ExecutionID != "" {
		if _, err := bundle.Executions.GetExecutionByID(ctx, cmd.ExecutionID); err == nil {
			logger.Info("enqueue: duplicate delivery, row exists",
				"orgId", cmd.OrgID, "executionId", cmd.ExecutionID)
			return nil
		} else if !errors.Is(err, core.ErrNotFound) {
			return fmt.Errorf("dedup lookup: %w", err)
		}
	}

	now := clock.Now()
	task, err := bundle.Tasks.GetTaskByID(ctx, cmd.TaskID)
	if err != nil {
		// FK is gone; ack and drop.
		logger.Warn("enqueue: missing task", "orgId", cmd.OrgID, "taskId", cmd.TaskID, "err", err)
		return nil
	}

	execID := cmd.ExecutionID
	if execID == "" {
		execID = ulid.Make().String()
	}
	tc := domain.TriggerType(cmd.TriggeredBy).Encode()
	exec := domain.Execution{
		ID:             execID,
		TaskID:         task.ID,
		RunnerID:       task.RunnerID,
		Script:         task.Script,
		InputValues:    cmd.InputValues,
		Priority:       cmd.Priority,
		TriggeredBy:    tc,
		IdempotencyKey: ptr.NilIfZero(cmd.IdempotencyKey),
		// Rides on the insert the run needs anyway: no extra write.
		TriggeredByUserID: ptr.NilIfZero(cmd.UserID),
		UpdatedAt:         now,
	}
	if cmd.ScheduleID != "" {
		s := cmd.ScheduleID
		exec.ScheduleID = &s
	}
	// The queue cap shared with the cron and trigger paths
	// (skip/terminate/queue) may drop the row.
	// The new row is never dispatched, but the run the API answered with
	// still gets a row (recordQueueLimitSkip).
	_, inserted, err := bundle.Inserter.InsertCapped(ctx, exec, task)
	if err != nil {
		if errors.Is(err, core.ErrConflict) {
			// The row already exists under another execution ID (same
			// idempotency key). Redelivery can never succeed - ack and drop
			// instead of NAK-looping a poison message through the queue.
			logger.Info("enqueue: duplicate idempotency key, row exists",
				"orgId", cmd.OrgID, "taskId", cmd.TaskID, "executionId", execID)
			return nil
		}
		return fmt.Errorf("insert pending: %w", err)
	}
	if !inserted {
		if cmd.ExecutionID == "" {
			return nil
		}
		if err := recordQueueLimitSkip(ctx, bundle, cmd.OrgID, exec, task, clock, logger); err != nil {
			return err
		}
		// Still wake the org: the skip may have triggered other tasks.
	}
	wake.Bump(cmd.OrgID, now.UnixMilli())
	if nudge != nil {
		nudge()
	}
	return nil
}

// recordQueueLimitSkip keeps a row for a run the queue cap dropped whose ID
// the API already handed out (a manual or bulk run), ended skipped with
// queue-limit, so the dashboard's run page shows why instead of a 404.
// dispatch_after is pushed out so no cycle can dispatch the row in the
// moment it is pending; a failed skip is retried by redelivery up to the
// dedup lookup, which then finds the row and stops, leaving it pending for an
// hour (one run over the cap, the rare cost of a failed write).
func recordQueueLimitSkip(ctx context.Context, bundle worker.OrgRepos, orgID string, exec domain.Execution, task domain.Task, clock timex.Clock, logger *slog.Logger) error {
	now := clock.Now()
	later := now.Add(time.Hour)
	exec.DispatchAfter = &later
	if _, err := bundle.Inserter.Insert(ctx, exec, task); err != nil {
		if errors.Is(err, core.ErrConflict) {
			return nil
		}
		return fmt.Errorf("insert queue-limit skip: %w", err)
	}
	reason := domain.EndReasonQueueLimit
	rows, err := bundle.Executions.MarkPendingTerminal(ctx, exec.ID, domain.ExecutionStatusSkip, reason, now, now)
	if err != nil {
		return fmt.Errorf("mark queue-limit skip: %w", err)
	}
	if rows == 1 {
		terminalize.RecordEvent(ctx, logger, bundle.Executions, exec.ID, now, domain.ExecutionEventSkipped,
			domain.EventDetail("endReason", string(reason)))
		exec.Status = domain.ExecutionStatusSkip
		terminalize.ExpandTriggers(ctx, terminalize.PostEffectsDeps{
			Tasks: bundle.Tasks, Triggers: bundle.Triggers, Execs: bundle.Executions, Inserter: bundle.Inserter,
		}, clock, logger, orgID, exec)
	}
	return nil
}
