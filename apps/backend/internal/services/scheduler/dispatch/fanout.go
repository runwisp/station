// This file holds the delivery side of dispatch: turning a won decision into a
// published cmd.execution.dispatch, and the fan-out loop that ships one sibling execution per extra connection.
// The decision logic that calls these lives in dispatch.go.
package dispatch

import (
	"context"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/services/scheduler/terminalize"
)

// publishDispatchCmd ships the dispatch command over the dispatch work
// queue. Failure to publish is logged; the row is already marked dispatched and
// Scheduler will reconcile via timeout on lost commands.
func (d *Dispatcher) publishDispatchCmd(ctx context.Context, orgID string, runner domain.Runner, task domain.Task, exec domain.Execution, conn domain.RunnerConnection) {
	if d.dispatchPublisher == nil {
		return
	}
	knobs := task.DaemonKnobs()
	cmd := msg.ExecutionDispatchCmd{
		OrgID:        orgID,
		RunnerID:     runner.ID,
		ConnectionID: conn.ID,
		ExecutionID:  exec.ID,
		TaskID:       task.ID,
		TaskName:     task.Name,
		Priority:     exec.Priority,
		Attempt:      exec.RetryAttempt + 1,
		TriggeredBy:  string(exec.TriggeredBy.Decode()),
		InputValues:  exec.InputValues,
		Script:       exec.Script,
		Timeout:      intOrZero(knobs.Timeout),
		Env:          knobs.Env,
		GracefulStop: knobs.GracefulStop,
		LogMaxSize:   knobs.LogMaxSize,
		LogOnFull:    knobs.LogOnFull,
		Failures:     knobs.Failures,
		LogStorage:   d.logStorage(task),
	}
	if err := d.dispatchPublisher.PublishDispatchCmd(ctx, cmd); err != nil {
		d.logger.Warn("dispatch: publish cmd failed; scheduler will reconcile",
			"orgId", orgID, "executionId", exec.ID, "connId", conn.ID, "err", err)
	}
}

// fanOutSiblings creates one extra running execution per additional
// connection, claiming a fresh concurrency slot for each. A claim failure on
// any sibling is treated as the runner-level overflow: the same task-config
// concurrency behavior applies (queue/skip/terminate). For simplicity we stop
// fanning out at the first claim failure;
// the parent dispatch already succeeded.
func (d *Dispatcher) fanOutSiblings(ctx context.Context, repo ExecutionRepo, inserter RetentionInserter, orgID string, parent domain.Execution, task domain.Task, runner domain.Runner, conns []domain.RunnerConnection, deadline *time.Time, now time.Time) {
	runnerLimit := intOrZero(runner.ConcurrencyLimit)
	taskLimit := intOrZero(task.ConcurrencyLimit)
	for _, conn := range conns {
		ok, err := d.concurrency.TryClaim(ctx, orgID, runner.ID, task.ID, runnerLimit, taskLimit)
		if err != nil {
			d.logger.Warn("dispatch: fan-out try-claim failed; stopping fan-out",
				"orgId", orgID, "executionId", parent.ID, "err", err)
			return
		}
		if !ok {
			// Treat partial fan-out failure as a no-op for the remaining
			// connections; the primary execution is already running.
			d.logger.Info("dispatch: fan-out concurrency slot unavailable",
				"orgId", orgID, "parentExecutionId", parent.ID,
				"runnerId", runner.ID, "connId", conn.ID)
			return
		}

		sibling := domain.Execution{
			ID:                     ulid.Make().String(),
			TaskID:                 parent.TaskID,
			RunnerID:               runner.ID,
			Script:                 parent.Script,
			InputValues:            parent.InputValues,
			Priority:               parent.Priority,
			ScheduleID:             parent.ScheduleID,
			TriggeredBy:            parent.TriggeredBy,
			TriggeredByExecutionID: parent.TriggeredByExecutionID,
			TriggeredByUserID:      parent.TriggeredByUserID,
			RetryAttempt:           parent.RetryAttempt,
			UpdatedAt:              now,
		}
		inserted, err := inserter.Insert(ctx, sibling, task)
		if err != nil {
			_ = d.concurrency.Release(ctx, orgID, runner.ID, task.ID)
			d.logger.Warn("dispatch: fan-out insert sibling failed",
				"orgId", orgID, "parentExecutionId", parent.ID, "err", err)
			return
		}
		rows, err := repo.MarkExecutionDispatched(ctx, inserted.ID, conn.ID, conn.Fingerprint, deadline, now.Add(d.ackTimeout), d.dispatchLogPath(orgID, inserted.ID, task), now)
		if err != nil {
			_ = d.concurrency.Release(ctx, orgID, runner.ID, task.ID)
			d.logger.Warn("dispatch: fan-out mark dispatched failed",
				"orgId", orgID, "siblingExecutionId", inserted.ID, "err", err)
			return
		}
		if rows == 0 {
			// Freshly-inserted sibling already moved out of `pending` - only
			// a concurrent stop can do that. Release the slot, skip publish.
			_ = d.concurrency.Release(ctx, orgID, runner.ID, task.ID)
			d.logger.Warn("dispatch: fan-out sibling lost race; skipping publish",
				"orgId", orgID, "siblingExecutionId", inserted.ID)
			return
		}
		d.publishDispatchCmd(ctx, orgID, runner, task, inserted, conn)
		terminalize.RecordEvent(ctx, d.logger, repo, inserted.ID, now, domain.ExecutionEventDispatched,
			domain.EventDetail("connectionId", conn.ID, "attempt", "1", "fanOutOf", parent.ID))
		d.logger.Info("dispatched fan-out sibling",
			"orgId", orgID,
			"parentExecutionId", parent.ID,
			"executionId", inserted.ID,
			"connId", conn.ID,
			"runnerId", runner.ID,
		)
	}
}
