package orgrepo

import (
	"context"
	"fmt"
	"time"

	"github.com/runwisp/station-backend/internal/platform/ptr"

	orgsqlc "github.com/runwisp/station-backend/internal/db/org/sqlc"
	"github.com/runwisp/station-backend/internal/domain"
)

// InsertTask writes a new task row, JSON-encoding script + input fields.
func (r *Repo) InsertTask(ctx context.Context, task domain.Task) (domain.Task, error) {
	c, err := encodeTaskColumns(task)
	if err != nil {
		return domain.Task{}, err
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
		OverriddenFields:    c.overriddenFields,
		Failures:            c.failures,
		ID:                  task.ID,
		RunnerID:            task.RunnerID,
		Name:                task.Name,
		TaskGroup:           ptr.NilIfZero(task.Group),
		ComposeService:      ptr.NilIfZero(task.ComposeService),
		ManualTrigger:       boolToInt64(!task.NoManualTrigger),
		Description:         ptr.NilIfZero(task.Description),
		Distribution:        string(task.Distribution),
		ConcurrencyLimit:    nullableIntToInt64(task.ConcurrencyLimit),
		ConcurrencyBehavior: string(task.ConcurrencyBehavior),
		MaxQueueSize:        nullableIntToInt64(task.MaxQueueSize),
		RestartPolicy:       string(task.RestartPolicy),
		RetryDelay:          nullableIntToInt64(task.RetryDelay),
		RetryBackoff:        c.retryBackoff,
		MaxRetries:          nullableIntToInt64(task.MaxRetries),
		Timeout:             nullableIntToInt64(task.Timeout),
		GracefulStop:        nullableIntToInt64(task.GracefulStop),
		LogMaxSize:          task.LogMaxSize,
		LogOnFull:           ptr.NilIfZero(task.LogOnFull),
		LogStorage:          ptr.NilIfZero(string(task.LogStorage)),
		Env:                 c.env,
		Secrets:             c.secrets,
		TomlSecretNames:     c.tomlSecretNames,
		CatchUp:             ptr.NilIfZero(string(task.CatchUp)),
		MaxCatchUpRuns:      nullableIntToInt64(task.MaxCatchUpRuns),
		Jitter:              nullableIntToInt64(task.Jitter),
		WarnAfter:           nullableIntToInt64(task.WarnAfter),
		Priority:            int64(task.Priority),
		Script:              rawJSONToString(task.Script),
		ResolvedScript:      rawJSONToString(task.ResolvedScript),
		Sync:                task.Sync,
		Enabled:             boolToInt64(task.Enabled),
		DeletedAt:           nullableTimeToEpochMS(task.DeletedAt),
		TomlSnapshot:        rawJSONToString(task.TOMLSnapshot),
		InputDefinition:     c.inputDefinition,
		InputValues:         c.inputValues,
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
	c, err := encodeTaskColumns(task)
	if err != nil {
		return domain.Task{}, err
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
		OverriddenFields:    c.overriddenFields,
		Failures:            c.failures,
		Name:                task.Name,
		TaskGroup:           ptr.NilIfZero(task.Group),
		ComposeService:      ptr.NilIfZero(task.ComposeService),
		ManualTrigger:       boolToInt64(!task.NoManualTrigger),
		Description:         ptr.NilIfZero(task.Description),
		Distribution:        string(task.Distribution),
		ConcurrencyLimit:    nullableIntToInt64(task.ConcurrencyLimit),
		ConcurrencyBehavior: string(task.ConcurrencyBehavior),
		MaxQueueSize:        nullableIntToInt64(task.MaxQueueSize),
		RestartPolicy:       string(task.RestartPolicy),
		RetryDelay:          nullableIntToInt64(task.RetryDelay),
		RetryBackoff:        c.retryBackoff,
		MaxRetries:          nullableIntToInt64(task.MaxRetries),
		Timeout:             nullableIntToInt64(task.Timeout),
		GracefulStop:        nullableIntToInt64(task.GracefulStop),
		LogMaxSize:          task.LogMaxSize,
		LogOnFull:           ptr.NilIfZero(task.LogOnFull),
		LogStorage:          ptr.NilIfZero(string(task.LogStorage)),
		Env:                 c.env,
		Secrets:             c.secrets,
		TomlSecretNames:     c.tomlSecretNames,
		CatchUp:             ptr.NilIfZero(string(task.CatchUp)),
		MaxCatchUpRuns:      nullableIntToInt64(task.MaxCatchUpRuns),
		Jitter:              nullableIntToInt64(task.Jitter),
		WarnAfter:           nullableIntToInt64(task.WarnAfter),
		Priority:            int64(task.Priority),
		Script:              rawJSONToString(task.Script),
		ResolvedScript:      rawJSONToString(task.ResolvedScript),
		Sync:                task.Sync,
		Enabled:             boolToInt64(task.Enabled),
		DeletedAt:           nullableTimeToEpochMS(task.DeletedAt),
		TomlSnapshot:        rawJSONToString(task.TOMLSnapshot),
		InputDefinition:     c.inputDefinition,
		InputValues:         c.inputValues,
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

// taskColumns are the task fields stored as encoded text (JSON or enum
// strings), shared by InsertTask and UpdateTask so both write them alike.
type taskColumns struct {
	inputDefinition, inputValues, env, secrets, tomlSecretNames, overriddenFields, failures, retryBackoff *string
}

func encodeTaskColumns(task domain.Task) (taskColumns, error) {
	var c taskColumns
	var err error
	if c.inputDefinition, err = toJSON(task.InputDefinition); err != nil {
		return c, fmt.Errorf("encode input_definition: %w", err)
	}
	if c.inputValues, err = toJSON(task.InputValues); err != nil {
		return c, fmt.Errorf("encode input_values: %w", err)
	}
	if c.env, err = toJSON(task.Env); err != nil {
		return c, fmt.Errorf("encode env: %w", err)
	}
	if c.secrets, err = toJSON(task.Secrets); err != nil {
		return c, fmt.Errorf("encode secrets: %w", err)
	}
	if c.tomlSecretNames, err = toJSON(task.TOMLSecretNames); err != nil {
		return c, fmt.Errorf("encode toml_secret_names: %w", err)
	}
	if c.overriddenFields, err = toJSON(task.OverriddenFields); err != nil {
		return c, fmt.Errorf("encode overridden_fields: %w", err)
	}
	if c.failures, err = toJSON(task.Failures); err != nil {
		return c, fmt.Errorf("encode failures: %w", err)
	}
	if task.RetryBackoff != nil {
		s := string(*task.RetryBackoff)
		c.retryBackoff = &s
	}
	return c, nil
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

// ListTasksByName returns the live copies of the task named name, one per
// runner, by runner.
func (r *Repo) ListTasksByName(ctx context.Context, name string) ([]domain.Task, error) {
	rows, err := r.q.ListTasksByName(ctx, orgsqlc.ListTasksByNameParams{OrgID: r.orgID, Name: name})
	if err != nil {
		return nil, err
	}
	out := make([]domain.Task, len(rows))
	for i, row := range rows {
		if out[i], err = toDisplayedTask(row.Task, row.DisplayName); err != nil {
			return nil, err
		}
	}
	return out, nil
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
// restartAt is when a restart was asked for, nil for a start or stop.
func (r *Repo) SetServiceDesiredState(ctx context.Context, id string, state domain.ServiceDesiredState, restartAt *time.Time) error {
	return r.q.SetTaskDesiredState(ctx, orgsqlc.SetTaskDesiredStateParams{
		OrgID:              r.orgID,
		DesiredState:       ptr.NilIfZero(string(state)),
		RestartRequestedAt: nullableTimeToEpochMS(restartAt),
		ID:                 id,
	})
}

// MissedServiceRestarts returns the IDs of the services whose restart the
// daemon behind connectionID was away for.
func (r *Repo) MissedServiceRestarts(ctx context.Context, connectionID string) ([]string, error) {
	return r.q.MissedServiceRestarts(ctx, orgsqlc.MissedServiceRestartsParams{OrgID: r.orgID, ConnectionID: connectionID})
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

func toDomainTask(row orgsqlc.Task) (domain.Task, error) {
	inputDef, err := fromJSON[domain.InputDefinition](row.InputDefinition)
	if err != nil {
		return domain.Task{}, fmt.Errorf("decode input_definition: %w", err)
	}
	inputValues, err := fromJSON[map[string]string](row.InputValues)
	if err != nil {
		return domain.Task{}, fmt.Errorf("decode input_values: %w", err)
	}
	env, err := fromJSON[map[string]string](row.Env)
	if err != nil {
		return domain.Task{}, fmt.Errorf("decode env: %w", err)
	}
	secrets, err := fromJSON[map[string]string](row.Secrets)
	if err != nil {
		return domain.Task{}, fmt.Errorf("decode secrets: %w", err)
	}
	tomlSecretNames, err := fromJSON[[]string](row.TomlSecretNames)
	if err != nil {
		return domain.Task{}, fmt.Errorf("decode toml_secret_names: %w", err)
	}
	overridden, err := fromJSON[[]string](row.OverriddenFields)
	if err != nil {
		return domain.Task{}, fmt.Errorf("decode overridden_fields: %w", err)
	}
	failures, err := fromJSON[[]string](row.Failures)
	if err != nil {
		return domain.Task{}, fmt.Errorf("decode failures: %w", err)
	}
	var retryBackoff *domain.RetryBackoff
	if row.RetryBackoff != nil {
		v := domain.RetryBackoff(*row.RetryBackoff)
		retryBackoff = &v
	}
	var restartBackoff *domain.ServiceRestartBackoff
	if row.RestartBackoff != nil {
		v := domain.ServiceRestartBackoff(*row.RestartBackoff)
		restartBackoff = &v
	}
	// A NULL kind is a plain task: a runwisp.toml sync only sets kind for
	// services. Reading it as "" leaked into the DTO (outside its enum), and the
	// dashboard's save echoed it back and failed validation.
	kind := domain.KindTask
	if row.Kind != nil && *row.Kind != "" {
		kind = domain.TaskKind(*row.Kind)
	}
	return domain.Task{
		Kind:                kind,
		Instances:           nullableInt64ToInt(row.Instances),
		Autostart:           row.Autostart != nil && *row.Autostart != 0,
		RestartDelay:        nullableInt64ToInt(row.RestartDelay),
		RestartBackoff:      restartBackoff,
		BackoffResetAfter:   nullableInt64ToInt(row.BackoffResetAfter),
		DesiredState:        domain.ServiceDesiredState(ptr.Deref(row.DesiredState)),
		OverriddenFields:    overridden,
		Failures:            failures,
		Secrets:             secrets,
		TOMLSecretNames:     tomlSecretNames,
		ID:                  row.ID,
		RunnerID:            row.RunnerID,
		Name:                row.Name,
		Group:               ptr.Deref(row.TaskGroup),
		ComposeService:      ptr.Deref(row.ComposeService),
		NoManualTrigger:     row.ManualTrigger == 0,
		Description:         ptr.Deref(row.Description),
		Distribution:        domain.Distribution(row.Distribution),
		ConcurrencyLimit:    nullableInt64ToInt(row.ConcurrencyLimit),
		ConcurrencyBehavior: domain.ConcurrencyBehavior(row.ConcurrencyBehavior),
		MaxQueueSize:        nullableInt64ToInt(row.MaxQueueSize),
		RestartPolicy:       domain.RestartPolicy(row.RestartPolicy),
		RetryDelay:          nullableInt64ToInt(row.RetryDelay),
		RetryBackoff:        retryBackoff,
		MaxRetries:          nullableInt64ToInt(row.MaxRetries),
		Timeout:             nullableInt64ToInt(row.Timeout),
		GracefulStop:        nullableInt64ToInt(row.GracefulStop),
		LogMaxSize:          row.LogMaxSize,
		LogOnFull:           ptr.Deref(row.LogOnFull),
		LogStorage:          domain.LogStorage(ptr.Deref(row.LogStorage)),
		Env:                 env,
		CatchUp:             domain.MissedRunPolicy(ptr.Deref(row.CatchUp)),
		MaxCatchUpRuns:      nullableInt64ToInt(row.MaxCatchUpRuns),
		Jitter:              nullableInt64ToInt(row.Jitter),
		WarnAfter:           nullableInt64ToInt(row.WarnAfter),
		Priority:            int(row.Priority),
		Script:              rawStringToJSON(row.Script),
		ResolvedScript:      rawStringToJSON(row.ResolvedScript),
		Sync:                row.Sync,
		Enabled:             int64ToBool(row.Enabled),
		DeletedAt:           nullableEpochMS(row.DeletedAt),
		TOMLSnapshot:        rawStringToJSON(row.TomlSnapshot),
		InputDefinition:     inputDef,
		InputValues:         domain.InputValues(inputValues),
		RetentionRuns:       nullableInt64ToInt(row.RetentionRuns),
		RetentionInterval:   nullableInt64MSToDuration(row.RetentionInterval),
		UpdatedAt:           epochMSToTime(row.UpdatedAt),
	}, nil
}

// ListExpiredTrashedTasks returns up to limit trashed tasks whose deleted_at
// predates cutoff, with the log archives of their runs.
// HardDeleteTrashedTasks deletes the rows once the archives are gone.
func (r *Repo) ListExpiredTrashedTasks(ctx context.Context, cutoffMs int64, limit int) (ids, paths []string, err error) {
	ids, err = r.q.ListExpiredTrashedTasks(ctx, orgsqlc.ListExpiredTrashedTasksParams{
		OrgID: r.orgID, Cutoff: cutoffMs, Limit: int64(limit),
	})
	if err != nil || len(ids) == 0 {
		return nil, nil, err
	}
	paths, err = r.q.ListLogPathsByTaskIDs(ctx, orgsqlc.ListLogPathsByTaskIDsParams{OrgID: r.orgID, IdsJson: idsJSON(ids)})
	if err != nil {
		return nil, nil, err
	}
	return ids, paths, nil
}

// HardDeleteTrashedTasks permanently deletes the listed trashed tasks still
// past cutoff; FK cascades take their schedules, triggers and runs.
func (r *Repo) HardDeleteTrashedTasks(ctx context.Context, ids []string, cutoffMs int64) error {
	_, err := r.q.HardDeleteTrashedTasks(ctx, orgsqlc.HardDeleteTrashedTasksParams{OrgID: r.orgID, IdsJson: idsJSON(ids), Cutoff: cutoffMs})
	return err
}
