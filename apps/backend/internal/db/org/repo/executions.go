package orgrepo

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	orgsqlc "github.com/runwisp/station-backend/internal/db/org/sqlc"
	"github.com/runwisp/station-backend/internal/domain"
)

// CountActiveByConnection returns the number of in-flight executions per open
// connection for one runner, keyed by connection id. Connections with nothing
// in flight are absent from the map. Feeds the connection DTO's
// runningExecutions (per-node distribution on a cluster, in-flight on a host).
func (r *Repo) CountActiveByConnection(ctx context.Context, runnerID string) (map[string]int, error) {
	rows, err := r.q.CountActiveByConnection(ctx, orgsqlc.CountActiveByConnectionParams{OrgID: r.orgID, RunnerID: runnerID})
	if err != nil {
		return nil, err
	}
	out := make(map[string]int, len(rows))
	for _, row := range rows {
		if row.ConnectionID == nil {
			continue
		}
		out[*row.ConnectionID] = int(row.N)
	}
	return out, nil
}

// RunTasks returns the task and runner of each of runIDs that exists and is
// not soft-deleted, keyed by run id.
func (r *Repo) RunTasks(ctx context.Context, runIDs []string) (map[string]domain.RunTask, error) {
	out := make(map[string]domain.RunTask, len(runIDs))
	if len(runIDs) == 0 {
		return out, nil
	}
	rows, err := r.q.ListRunTasksByIDs(ctx, orgsqlc.ListRunTasksByIDsParams{OrgID: r.orgID, IdsJson: idsJSON(runIDs)})
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.ID] = domain.RunTask{
			TaskID: row.TaskID, TaskName: row.TaskName, RunnerID: row.RunnerID,
			TaskCounter: row.TaskCounter, StartedAt: nullableEpochMS(row.StartedAt),
		}
	}
	return out, nil
}

// LatestExecByTask returns the newest execution of each of taskIDs, keyed by
// task id.
// Tasks with no non-deleted execution are absent from the map. Feeds the
// tasks-list DTO's lastRun* fields (runner overview activity table).
func (r *Repo) LatestExecByTask(ctx context.Context, taskIDs []string) (map[string]domain.TaskLatestRun, error) {
	rows, err := r.q.LatestExecutionByTask(ctx, orgsqlc.LatestExecutionByTaskParams{OrgID: r.orgID, IdsJson: idsJSON(taskIDs)})
	if err != nil {
		return nil, err
	}
	out := make(map[string]domain.TaskLatestRun, len(rows))
	for _, row := range rows {
		out[row.TaskID] = domain.TaskLatestRun{
			ExecutionID: row.ID,
			Status:      domain.ExecutionStatus(row.Status),
			CreatedAt:   epochMSToTime(row.CreatedAt),
			StartedAt:   nullableEpochMS(row.StartedAt),
			FinishedAt:  nullableEpochMS(row.FinishedAt),
		}
	}
	return out, nil
}

// InsertExecutionPending creates a row in `pending` state. Reads only the
// fields the SQL touches at insert time; `Status`, `DispatchAttempts` and
// `ExpectedTerminalBy` come from schema defaults and `TaskCounter` from the
// insert itself, all populated on the returned domain object.
func (r *Repo) InsertExecutionPending(ctx context.Context, exec domain.Execution) (domain.Execution, error) {
	inputValues, err := toJSON(exec.InputValues)
	if err != nil {
		return domain.Execution{}, fmt.Errorf("encode input_values: %w", err)
	}
	createdAt := exec.CreatedAt
	if createdAt.IsZero() {
		createdAt = exec.UpdatedAt
	}
	row, err := r.q.InsertExecutionPending(ctx, orgsqlc.InsertExecutionPendingParams{
		OrgID:                  r.orgID,
		ID:                     exec.ID,
		TaskID:                 exec.TaskID,
		ScheduleID:             exec.ScheduleID,
		RunnerID:               exec.RunnerID,
		Script:                 rawJSONToString(exec.Script),
		InputValues:            inputValues,
		RetryOfExecutionID:     exec.RetryOfExecutionID,
		RetryAttempt:           int64(exec.RetryAttempt),
		DispatchAfter:          nullableTimeToEpochMS(exec.DispatchAfter),
		Priority:               int64(exec.Priority),
		TriggeredBy:            string(exec.TriggeredBy),
		TriggeredByExecutionID: exec.TriggeredByExecutionID,
		IdempotencyKey:         exec.IdempotencyKey,
		TriggeredByUserID:      exec.TriggeredByUserID,
		AlertAt:                nullableTimeToEpochMS(exec.AlertAt),
		CreatedAt:              timeToEpochMS(createdAt),
		UpdatedAt:              timeToEpochMS(exec.UpdatedAt),
	})
	if errors.Is(err, sql.ErrNoRows) {
		// The counter bump found no task row, so nothing was inserted.
		return domain.Execution{}, fmt.Errorf("orgrepo: insert execution: task %s does not exist", exec.TaskID)
	}
	if err != nil {
		// A UNIQUE violation on (task_id, idempotency_key) or the primary key
		// means the row already exists (deterministic cron-fire key claimed by
		// a concurrent writer, or a redelivery) - surface the
		// core.ErrConflict sentinel so callers treat it as already-done.
		return domain.Execution{}, mapConflict(err)
	}
	return toDomainExecution(row)
}

// ExecutionIDByIdempotencyKey returns the run of the task created under key, or
// core.ErrNotFound.
func (r *Repo) ExecutionIDByIdempotencyKey(ctx context.Context, taskID, key string) (string, error) {
	id, err := r.q.ExecutionIDByIdempotencyKey(ctx, orgsqlc.ExecutionIDByIdempotencyKeyParams{
		OrgID: r.orgID, TaskID: taskID, IdempotencyKey: &key,
	})
	return id, mapNotFound(err)
}

// InsertServiceExecution records a service instance's run, which its daemon
// started on its own, as dispatched on exec.RunnerConnectionID. Reports
// whether this call inserted it: false when the run is already recorded or
// its task is gone.
func (r *Repo) InsertServiceExecution(ctx context.Context, exec domain.Execution) (bool, error) {
	createdAt := timeToEpochMS(exec.CreatedAt)
	rows, err := r.q.InsertServiceExecution(ctx, orgsqlc.InsertServiceExecutionParams{
		OrgID:           r.orgID,
		ID:              exec.ID,
		TaskID:          exec.TaskID,
		RunnerID:        exec.RunnerID,
		ConnectionID:    exec.RunnerConnectionID,
		Fingerprint:     exec.RunnerConnectionFingerprint,
		TriggeredBy:     string(domain.TriggerCodeService),
		ServiceInstance: nullableIntToInt64(exec.ServiceInstance),
		CreatedAt:       &createdAt,
	})
	return rows == 1, err
}
