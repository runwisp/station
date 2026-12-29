package orgrepo

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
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
// is a streamed run's chunk prefix, nil otherwise; script is the command the
// run starts with.
func (r *Repo) MarkExecutionDispatched(
	ctx context.Context,
	id, connectionID string,
	fingerprint *string,
	expectedTerminalBy *time.Time,
	ackDeadline time.Time,
	logPath *string,
	script json.RawMessage,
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
		Script:                      rawJSONToString(script),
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
// Reports whether the row moved, and whether that armed its run.long_running
// alert.
func (r *Repo) MarkExecutionRunning(ctx context.Context, id, runnerID string, startedAt, ackedAt, updatedAt time.Time) (won, alertArmed bool, err error) {
	startedMs := timeToEpochMS(startedAt)
	ackedMs := timeToEpochMS(ackedAt)
	alertAt, err := r.q.MarkExecutionRunning(ctx, orgsqlc.MarkExecutionRunningParams{
		OrgID:         r.orgID,
		StartedAt:     &startedMs,
		DaemonAckedAt: &ackedMs,
		UpdatedAt:     timeToEpochMS(updatedAt),
		ID:            id,
		RunnerID:      ptr.NilIfZero(runnerID),
	})
	if errors.Is(err, sql.ErrNoRows) {
		return false, false, nil
	}
	return err == nil, alertAt != nil, err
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
	return r.q.MarkExecutionTerminalIfActive(ctx, r.terminalParams(id, status, finishedAt, exitCode, endReason, logPath, logSize, report, updatedAt))
}

// CorrectLostExecution replaces the station's guess at how a run ended
// (crashed/connection-lost, stopped/abandoned) with the runner's own terminal
// report. Returns 0 rows unless the row still holds such a guess.
func (r *Repo) CorrectLostExecution(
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
	// Both queries write the same columns; the conversion stops compiling
	// if they ever diverge.
	return r.q.CorrectLostExecution(ctx, orgsqlc.CorrectLostExecutionParams(
		r.terminalParams(id, status, finishedAt, exitCode, endReason, logPath, logSize, report, updatedAt),
	))
}

// terminalParams maps a terminal report onto the row's columns.
func (r *Repo) terminalParams(
	id string,
	status domain.ExecutionStatus,
	finishedAt *time.Time,
	exitCode *int,
	endReason *domain.EndReason,
	logPath *string,
	logSize *int64,
	report domain.TerminalReport,
	updatedAt time.Time,
) orgsqlc.MarkExecutionTerminalIfActiveParams {
	var endReasonStr *string
	if endReason != nil {
		s := string(*endReason)
		endReasonStr = &s
	}
	return orgsqlc.MarkExecutionTerminalIfActiveParams{
		OrgID:            r.orgID,
		Status:           string(status),
		FinishedAt:       nullableTimeToEpochMS(finishedAt),
		ExitCode:         nullableIntToInt64(exitCode),
		EndReason:        endReasonStr,
		LogPath:          logPath,
		LogSize:          logSize,
		IsFailure:        nullableBoolToInt64(report.IsFailure),
		PeakMemoryBytes:  report.PeakMemoryBytes,
		CpuTimeMs:        report.CPUTimeMs,
		MemoryKibSeconds: report.MemoryKiBSeconds,
		Signal:           ptr.NilIfZero(report.Signal),
		LogFirstLine:     ptr.NilIfZero(report.LogFirstLine),
		UpdatedAt:        timeToEpochMS(updatedAt),
		ID:               id,
	}
}

// StopLostExecution moves a crashed/connection-lost row to stopped/abandoned
// (a user's stop for a run its runner may still be running).
func (r *Repo) StopLostExecution(ctx context.Context, id string, updatedAt time.Time) (int64, error) {
	return r.q.StopLostExecution(ctx, orgsqlc.StopLostExecutionParams{OrgID: r.orgID, ID: id, UpdatedAt: timeToEpochMS(updatedAt)})
}

// ResumeLostExecution moves runnerID's crashed/connection-lost row back to
// running on connectionID (its runner reconnected still running it).
func (r *Repo) ResumeLostExecution(ctx context.Context, id, runnerID, connectionID string, updatedAt time.Time) (int64, error) {
	return r.q.ResumeLostExecution(ctx, orgsqlc.ResumeLostExecutionParams{
		OrgID: r.orgID, ID: id, RunnerID: runnerID, RunnerConnectionID: &connectionID, UpdatedAt: timeToEpochMS(updatedAt),
	})
}

// AttachExecutionLogArchive sets log_path/log_size on an already-terminal
// row that has none yet. Backs the daemon's post-upload second terminal
// update (the one that loses the guarded terminal race by design). Returns
// rows affected: 0 means the row is still active, already has an archive,
// or doesn't exist.
func (r *Repo) AttachExecutionLogArchive(ctx context.Context, id, logPath string, logSize int64, report domain.TerminalReport, updatedAt time.Time) (int64, error) {
	return r.q.AttachExecutionLogArchive(ctx, orgsqlc.AttachExecutionLogArchiveParams{
		OrgID:            r.orgID,
		LogPath:          &logPath,
		LogSize:          &logSize,
		IsFailure:        nullableBoolToInt64(report.IsFailure),
		PeakMemoryBytes:  report.PeakMemoryBytes,
		CpuTimeMs:        report.CPUTimeMs,
		MemoryKibSeconds: report.MemoryKiBSeconds,
		Signal:           ptr.NilIfZero(report.Signal),
		LogFirstLine:     ptr.NilIfZero(report.LogFirstLine),
		UpdatedAt:        timeToEpochMS(updatedAt),
		ID:               id,
	})
}

// MarkPendingTerminal ends a still-pending row (status + end_reason) without
// it ever dispatching. Returns rows affected: 0 means the row is no longer
// pending (a concurrent dispatch claimed it, or it already ended), and the
// caller must not emit anything for it.
func (r *Repo) MarkPendingTerminal(ctx context.Context, id string, status domain.ExecutionStatus, reason domain.EndReason, finishedAt, updatedAt time.Time) (int64, error) {
	finishedMs := timeToEpochMS(finishedAt)
	reasonStr := string(reason)
	return r.q.MarkPendingTerminal(ctx, orgsqlc.MarkPendingTerminalParams{
		OrgID:      r.orgID,
		Status:     string(status),
		FinishedAt: &finishedMs,
		EndReason:  &reasonStr,
		UpdatedAt:  timeToEpochMS(updatedAt),
		ID:         id,
	})
}
