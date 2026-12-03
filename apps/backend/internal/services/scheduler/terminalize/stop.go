package terminalize

import (
	"context"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/services/scheduler/timeouts"
)

// StopRepo is the per-org surface RequestStop writes through.
type StopRepo interface {
	EventRepo
	MarkExecutionStopping(ctx context.Context, id string, stopDeadline, updatedAt time.Time) (int64, error)
}

// RequestStop asks the runner to stop a dispatched or running execution: the
// guarded dispatched/running -> stopping UPDATE arms the stop deadline (the
// row's ack_deadline), and only the caller that wins it sends
// cmd.execution.stop and records the stop-requested timeline entry, so a
// redelivered stop intent never stops the run twice. exec is the row as
// loaded; its runner_connection_id rides along on the cmd. gracefulStopMs is
// the task's gracefulStop (nil: the daemon default), which the deadline
// leaves the run to shut down in (timeouts.StopDeadline).
//
// The scheduler is the only sender of cmd.execution.stop: the statewriter
// (a user's stop) and the dispatcher (concurrencyBehavior=terminate) both
// call this. The caller makes sure the org is woken at the returned
// deadline (the worker's own re-park covers it; anyone else bumps the wake
// index), so the sweep can end the row stopped/abandoned if the runner never
// reports a terminal state.
//
// Returns the armed deadline and whether this caller won; won=false (the row
// is pending, already stopping, or terminal) means nothing was written or
// sent.
func (t *Terminalizer) RequestStop(ctx context.Context, repo StopRepo, orgID string, exec domain.Execution, gracefulStopMs *int, reason string) (time.Time, bool, error) {
	now := t.clock.Now()
	deadline := timeouts.StopDeadline(now, gracefulStopMs)
	rows, err := repo.MarkExecutionStopping(ctx, exec.ID, deadline, now)
	if err != nil || rows == 0 {
		return time.Time{}, false, err
	}
	cmd := msg.ExecutionStopCmd{
		OrgID:       orgID,
		RunnerID:    exec.RunnerID,
		ExecutionID: exec.ID,
		Reason:      reason,
		Deadline:    deadline,
	}
	if exec.RunnerConnectionID != nil {
		cmd.ConnectionID = *exec.RunnerConnectionID
	}
	if exec.RunnerConnectionFingerprint != nil {
		cmd.Fingerprint = *exec.RunnerConnectionFingerprint
	}
	if t.stops == nil {
		t.logger.Warn("terminalize: no stop publisher; stop deadline will reconcile",
			"orgId", orgID, "executionId", exec.ID)
	} else if err := t.stops.Publish(ctx, msg.TopicExecutionStop, cmd); err != nil {
		// The row is stopping either way: the deadline sweep ends it
		// stopped/abandoned if the runner never hears about the stop.
		t.logger.Warn("terminalize: publish stop cmd", "orgId", orgID, "executionId", exec.ID, "err", err)
	}
	RecordEvent(ctx, t.logger, repo, exec.ID, now, domain.ExecutionEventStopRequested,
		domain.EventDetail("reason", reason))
	return deadline, true, nil
}

// ResendStop sends cmd.execution.stop for exec over connectionID, for a run the
// station already ended stopped/abandoned because its runner was away, and
// records it on the timeline with note. Nothing on the row changes: the
// runner's terminal report corrects it.
func (t *Terminalizer) ResendStop(ctx context.Context, repo EventRepo, orgID string, exec domain.Execution, connectionID, note string) {
	if t.stops == nil {
		return
	}
	cmd := msg.ExecutionStopCmd{
		OrgID:        orgID,
		RunnerID:     exec.RunnerID,
		ExecutionID:  exec.ID,
		ConnectionID: connectionID,
		Reason:       string(domain.EndReasonManualStop),
		Deadline:     timeouts.StopDeadline(t.clock.Now(), nil),
	}
	if exec.RunnerConnectionFingerprint != nil {
		cmd.Fingerprint = *exec.RunnerConnectionFingerprint
	}
	if err := t.stops.Publish(ctx, msg.TopicExecutionStop, cmd); err != nil {
		t.logger.Warn("terminalize: resend stop", "orgId", orgID, "executionId", exec.ID, "err", err)
		return
	}
	RecordEvent(ctx, t.logger, repo, exec.ID, t.clock.Now(), domain.ExecutionEventStopRequested,
		domain.EventDetail("reason", note))
}
