package orgrepo

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/runwisp/station-backend/internal/platform/ptr"

	orgsqlc "github.com/runwisp/station-backend/internal/db/org/sqlc"
	"github.com/runwisp/station-backend/internal/domain"
)

// InsertTask writes a new task row, JSON-encoding script + input fields.
func (r *Repo) InsertTask(ctx context.Context, task domain.Task) (domain.Task, error) {
	inputDefStr, err := jsonAnyToString(task.InputDefinition)
	if err != nil {
		return domain.Task{}, fmt.Errorf("encode input_definition: %w", err)
	}
	inputValuesStr, err := jsonAnyToString(task.InputValues)
	if err != nil {
		return domain.Task{}, fmt.Errorf("encode input_values: %w", err)
	}
	envStr, err := mapToJSONString(task.Env)
	if err != nil {
		return domain.Task{}, fmt.Errorf("encode env: %w", err)
	}
	overriddenStr, err := sliceToJSONString(task.OverriddenFields)
	if err != nil {
		return domain.Task{}, fmt.Errorf("encode overridden_fields: %w", err)
	}
	failuresStr, err := sliceToJSONString(task.Failures)
	if err != nil {
		return domain.Task{}, fmt.Errorf("encode failures: %w", err)
	}
	var retryBackoff *string
	if task.RetryBackoff != nil {
		s := string(*task.RetryBackoff)
		retryBackoff = &s
	}
	row, err := r.q.InsertTask(ctx, orgsqlc.InsertTaskParams{
		OrgID:               r.orgID,
		Kind:                ptr.NilIfZero(string(task.Kind)),
		Instances:           nullableIntToInt64(task.Instances),
		Autostart:           boolToNullableInt64(task.Autostart),
		RestartDelay:        nullableIntToInt64(task.RestartDelay),
		RestartBackoff:      serviceBackoffToString(task.RestartBackoff),
		BackoffResetAfter:   nullableIntToInt64(task.BackoffResetAfter),
		DesiredState:        ptr.NilIfZero(string(task.DesiredState)),
		OverriddenFields:    overriddenStr,
		Failures:            failuresStr,
		ID:                  task.ID,
		RunnerID:            task.RunnerID,
		Name:                task.Name,
		TaskGroup:           ptr.NilIfZero(task.Group),
		ComposeService:      ptr.NilIfZero(task.ComposeService),
		Description:         ptr.NilIfZero(task.Description),
		Distribution:        string(task.Distribution),
		ConcurrencyLimit:    nullableIntToInt64(task.ConcurrencyLimit),
		ConcurrencyBehavior: string(task.ConcurrencyBehavior),
		MaxQueueSize:        nullableIntToInt64(task.MaxQueueSize),
		RestartPolicy:       string(task.RestartPolicy),
		RetryDelay:          nullableIntToInt64(task.RetryDelay),
		RetryBackoff:        retryBackoff,
		MaxRetries:          nullableIntToInt64(task.MaxRetries),
		Timeout:             nullableIntToInt64(task.Timeout),
		GracefulStop:        nullableIntToInt64(task.GracefulStop),
		LogMaxSize:          task.LogMaxSize,
		LogOnFull:           ptr.NilIfZero(task.LogOnFull),
		LogStorage:          ptr.NilIfZero(string(task.LogStorage)),
		Env:                 envStr,
		CatchUp:             ptr.NilIfZero(string(task.CatchUp)),
		MaxCatchUpRuns:      nullableIntToInt64(task.MaxCatchUpRuns),
		Jitter:              nullableIntToInt64(task.Jitter),
		Priority:            int64(task.Priority),
		Script:              rawJSONToString(task.Script),
		ResolvedScript:      rawJSONToString(task.ResolvedScript),
		Sync:                task.Sync,
		Enabled:             boolToInt64(task.Enabled),
		DeletedAt:           nullableTimeToEpochMS(task.DeletedAt),
		TomlSnapshot:        rawJSONToString(task.TOMLSnapshot),
		InputDefinition:     inputDefStr,
		InputValues:         inputValuesStr,
		RetentionRuns:       nullableIntToInt64(task.RetentionRuns),
		RetentionInterval:   nullableDurationToInt64MS(task.RetentionInterval),
		UpdatedAt:           timeToEpochMS(task.UpdatedAt),
	})
	if err != nil {
		return domain.Task{}, err
	}
	return toDisplayedTask(row.Task, row.DisplayName)
}

// UpdateTask writes a full task patch (every field overwritten). runnerId is
// immutable and must be enforced by callers: the underlying SQL does not
// touch the runner_id column.
func (r *Repo) UpdateTask(ctx context.Context, task domain.Task) (domain.Task, error) {
	inputDefStr, err := jsonAnyToString(task.InputDefinition)
	if err != nil {
		return domain.Task{}, fmt.Errorf("encode input_definition: %w", err)
	}
	inputValuesStr, err := jsonAnyToString(task.InputValues)
	if err != nil {
		return domain.Task{}, fmt.Errorf("encode input_values: %w", err)
	}
	envStr, err := mapToJSONString(task.Env)
	if err != nil {
		return domain.Task{}, fmt.Errorf("encode env: %w", err)
	}
	overriddenStr, err := sliceToJSONString(task.OverriddenFields)
	if err != nil {
		return domain.Task{}, fmt.Errorf("encode overridden_fields: %w", err)
	}
	failuresStr, err := sliceToJSONString(task.Failures)
	if err != nil {
		return domain.Task{}, fmt.Errorf("encode failures: %w", err)
	}
	var retryBackoff *string
	if task.RetryBackoff != nil {
		s := string(*task.RetryBackoff)
		retryBackoff = &s
	}
	row, err := r.q.UpdateTask(ctx, orgsqlc.UpdateTaskParams{
		OrgID:               r.orgID,
		Kind:                ptr.NilIfZero(string(task.Kind)),
		Instances:           nullableIntToInt64(task.Instances),
		Autostart:           boolToNullableInt64(task.Autostart),
		RestartDelay:        nullableIntToInt64(task.RestartDelay),
		RestartBackoff:      serviceBackoffToString(task.RestartBackoff),
		BackoffResetAfter:   nullableIntToInt64(task.BackoffResetAfter),
		DesiredState:        ptr.NilIfZero(string(task.DesiredState)),
		OverriddenFields:    overriddenStr,
		Failures:            failuresStr,
		Name:                task.Name,
		TaskGroup:           ptr.NilIfZero(task.Group),
		ComposeService:      ptr.NilIfZero(task.ComposeService),
		Description:         ptr.NilIfZero(task.Description),
		Distribution:        string(task.Distribution),
		ConcurrencyLimit:    nullableIntToInt64(task.ConcurrencyLimit),
		ConcurrencyBehavior: string(task.ConcurrencyBehavior),
		MaxQueueSize:        nullableIntToInt64(task.MaxQueueSize),
		RestartPolicy:       string(task.RestartPolicy),
		RetryDelay:          nullableIntToInt64(task.RetryDelay),
		RetryBackoff:        retryBackoff,
		MaxRetries:          nullableIntToInt64(task.MaxRetries),
		Timeout:             nullableIntToInt64(task.Timeout),
		GracefulStop:        nullableIntToInt64(task.GracefulStop),
		LogMaxSize:          task.LogMaxSize,
		LogOnFull:           ptr.NilIfZero(task.LogOnFull),
		LogStorage:          ptr.NilIfZero(string(task.LogStorage)),
		Env:                 envStr,
		CatchUp:             ptr.NilIfZero(string(task.CatchUp)),
		MaxCatchUpRuns:      nullableIntToInt64(task.MaxCatchUpRuns),
		Jitter:              nullableIntToInt64(task.Jitter),
		Priority:            int64(task.Priority),
		Script:              rawJSONToString(task.Script),
		ResolvedScript:      rawJSONToString(task.ResolvedScript),
		Sync:                task.Sync,
		Enabled:             boolToInt64(task.Enabled),
		DeletedAt:           nullableTimeToEpochMS(task.DeletedAt),
		TomlSnapshot:        rawJSONToString(task.TOMLSnapshot),
		InputDefinition:     inputDefStr,
		InputValues:         inputValuesStr,
		RetentionRuns:       nullableIntToInt64(task.RetentionRuns),
		RetentionInterval:   nullableDurationToInt64MS(task.RetentionInterval),
		UpdatedAt:           timeToEpochMS(task.UpdatedAt),
		ID:                  task.ID,
	})
	if err != nil {
		return domain.Task{}, mapNotFound(err)
	}
	return toDisplayedTask(row.Task, row.DisplayName)
}

// GetTaskByID fetches a task by primary key.
func (r *Repo) GetTaskByID(ctx context.Context, id string) (domain.Task, error) {
	row, err := r.q.GetTaskByID(ctx, orgsqlc.GetTaskByIDParams{OrgID: r.orgID, ID: id})
	if err != nil {
		return domain.Task{}, mapNotFound(err)
	}
	return toDisplayedTask(row.Task, row.DisplayName)
}

// GetTaskByRunnerName fetches a task by (runner_id, name): the unique index
// enforced by the schema.
func (r *Repo) GetTaskByRunnerName(ctx context.Context, runnerID, name string) (domain.Task, error) {
	row, err := r.q.GetTaskByRunnerName(ctx, orgsqlc.GetTaskByRunnerNameParams{
		OrgID:    r.orgID,
		RunnerID: runnerID,
		Name:     name,
	})
	if err != nil {
		return domain.Task{}, mapNotFound(err)
	}
	return toDomainTask(row)
}

// ListTasksByRunnerID returns every task assigned to runnerID.
func (r *Repo) ListTasksByRunnerID(ctx context.Context, runnerID string) ([]domain.Task, error) {
	rows, err := r.q.ListTasksByRunnerID(ctx, orgsqlc.ListTasksByRunnerIDParams{OrgID: r.orgID, RunnerID: runnerID})
	if err != nil {
		return nil, err
	}
	return mapRows(rows, toDomainTask)
}

// CountTasks counts the org's tasks, trashed ones included.
func (r *Repo) CountTasks(ctx context.Context) (int64, error) {
	return r.q.CountTasks(ctx, r.orgID)
}

// DeleteTask removes a task. FK cascades take down schedules and triggers.
// SetServiceDesiredState writes only the desired_state column (no full-task
// rewrite, no updated_at bump) for a ControlService start/stop/restart.
func (r *Repo) SetServiceDesiredState(ctx context.Context, id string, state domain.ServiceDesiredState) error {
	return r.q.SetTaskDesiredState(ctx, orgsqlc.SetTaskDesiredStateParams{
		OrgID:        r.orgID,
		DesiredState: ptr.NilIfZero(string(state)),
		ID:           id,
	})
}

func (r *Repo) DeleteTask(ctx context.Context, id string) error {
	return r.q.DeleteTask(ctx, orgsqlc.DeleteTaskParams{OrgID: r.orgID, ID: id})
}

// toDisplayedTask is toDomainTask for the reads that also select
// task_display_name.
func toDisplayedTask(row orgsqlc.Task, displayName string) (domain.Task, error) {
	t, err := toDomainTask(row)
	t.DisplayName = displayName
	return t, err
}

