package orgrepo

import (
	"context"
	"time"

	"github.com/runwisp/station-backend/internal/platform/ptr"

	orgsqlc "github.com/runwisp/station-backend/internal/db/org/sqlc"
	"github.com/runwisp/station-backend/internal/domain"
)

// MarkExecutionDispatched flips a pending execution to dispatched, records
// which connection took it, and arms the ack deadline. Increments
// dispatch_attempts in the SQL. Returns rows affected - 0 means a concurrent
// claimant already moved the row off pending; the caller must release the
// concurrency slot it claimed and must not publish the dispatch cmd. logPath
// is a streamed run's chunk prefix, nil otherwise.
func (r *Repo) MarkExecutionDispatched(
	ctx context.Context,
	id, connectionID string,
	fingerprint *string,
	expectedTerminalBy *time.Time,
	ackDeadline time.Time,
	logPath *string,
	updatedAt time.Time,
) (int64, error) {
	ackMs := timeToEpochMS(ackDeadline)
	return r.q.MarkExecutionDispatched(ctx, orgsqlc.MarkExecutionDispatchedParams{
		OrgID:                       r.orgID,
		RunnerConnectionID:          &connectionID,
		RunnerConnectionFingerprint: fingerprint,
		ExpectedTerminalBy:          nullableTimeToEpochMS(expectedTerminalBy),
		AckDeadline:                 &ackMs,
		LogPath:                     logPath,
		UpdatedAt:                   timeToEpochMS(updatedAt),
		ID:                          id,
	})
}

// MarkExecutionRedispatched re-targets an unacked dispatched execution at a
// (possibly new) connection and arms a fresh ack deadline. Returns rows
// affected: 0 means the row acked/terminalized concurrently and the caller
// must not re-publish the dispatch cmd.
func (r *Repo) MarkExecutionRedispatched(
	ctx context.Context,
	id, connectionID string,
	fingerprint *string,
	ackDeadline time.Time,
	updatedAt time.Time,
) (int64, error) {
	ackMs := timeToEpochMS(ackDeadline)
	return r.q.MarkExecutionRedispatched(ctx, orgsqlc.MarkExecutionRedispatchedParams{
		OrgID:                       r.orgID,
		RunnerConnectionID:          &connectionID,
		RunnerConnectionFingerprint: fingerprint,
		AckDeadline:                 &ackMs,
		UpdatedAt:                   timeToEpochMS(updatedAt),
		ID:                          id,
	})
}

// MarkExecutionAcked records the daemon's ok dispatch result. Returns rows
// affected: 0 means the row already acked, started, or terminalized, or
// belongs to another runner than runnerID ("" skips that check).
func (r *Repo) MarkExecutionAcked(ctx context.Context, id, runnerID string, ackedAt, updatedAt time.Time) (int64, error) {
	ackedMs := timeToEpochMS(ackedAt)
	return r.q.MarkExecutionAcked(ctx, orgsqlc.MarkExecutionAckedParams{
		OrgID:         r.orgID,
		DaemonAckedAt: &ackedMs,
		UpdatedAt:     timeToEpochMS(updatedAt),
		ID:            id,
		RunnerID:      ptr.NilIfZero(runnerID),
	})
}

// MarkExecutionRunning flips dispatched → running on the daemon's running
// update; doubles as the implicit ack for old daemons. startedAt comes from
// the daemon when available. runnerID scopes it like MarkExecutionAcked.
// Returns rows affected.
func (r *Repo) MarkExecutionRunning(ctx context.Context, id, runnerID string, startedAt, ackedAt, updatedAt time.Time) (int64, error) {
	startedMs := timeToEpochMS(startedAt)
	ackedMs := timeToEpochMS(ackedAt)
	return r.q.MarkExecutionRunning(ctx, orgsqlc.MarkExecutionRunningParams{
		OrgID:         r.orgID,
		StartedAt:     &startedMs,
		DaemonAckedAt: &ackedMs,
		UpdatedAt:     timeToEpochMS(updatedAt),
		ID:            id,
		RunnerID:      ptr.NilIfZero(runnerID),
	})
}

// MarkExecutionStopping flips a dispatched/running execution to stopping and
// arms the stop deadline (rides ack_deadline). Returns rows affected.
func (r *Repo) MarkExecutionStopping(ctx context.Context, id string, stopDeadline, updatedAt time.Time) (int64, error) {
	deadlineMs := timeToEpochMS(stopDeadline)
	return r.q.MarkExecutionStopping(ctx, orgsqlc.MarkExecutionStoppingParams{
		OrgID:       r.orgID,
		AckDeadline: &deadlineMs,
		UpdatedAt:   timeToEpochMS(updatedAt),
		ID:          id,
	})
}

// MarkExecutionTerminalIfActive applies a terminal transition only when the
// row is still active (pending/dispatched/running/stopping). Returns rows
// affected: the exactly-once gate for terminal side effects.
func (r *Repo) MarkExecutionTerminalIfActive(
	ctx context.Context,
	id string,
	status domain.ExecutionStatus,
	finishedAt *time.Time,
	exitCode *int,
	endReason *domain.EndReason,
	logPath *string,
	logSize *int64,
	report domain.TerminalReport,
	updatedAt time.Time,
) (int64, error) {
	var endReasonStr *string
	if endReason != nil {
		s := string(*endReason)
		endReasonStr = &s
	}
	return r.q.MarkExecutionTerminalIfActive(ctx, orgsqlc.MarkExecutionTerminalIfActiveParams{
		OrgID:           r.orgID,
		Status:          string(status),
		FinishedAt:      nullableTimeToEpochMS(finishedAt),
		ExitCode:        nullableIntToInt64(exitCode),
		EndReason:       endReasonStr,
		LogPath:         logPath,
		LogSize:         logSize,
		IsFailure:       nullableBoolToInt64(report.IsFailure),
		PeakMemoryBytes: report.PeakMemoryBytes,
		CpuTimeMs:       report.CPUTimeMs,
		UpdatedAt:       timeToEpochMS(updatedAt),
		ID:              id,
	})
}

// CorrectLostExecution replaces the station's guess at how a run ended
// (crashed/connection-lost, stopped/abandoned) with the runner's own terminal
// report. Returns 0 rows unless the row still holds such a guess.
// StopLostExecution moves a crashed/connection-lost row to stopped/abandoned
// (a user's stop for a run its runner may still be running).
func (r *Repo) StopLostExecution(ctx context.Context, id string, updatedAt time.Time) (int64, error) {
	return r.q.StopLostExecution(ctx, orgsqlc.StopLostExecutionParams{OrgID: r.orgID, ID: id, UpdatedAt: timeToEpochMS(updatedAt)})
}

