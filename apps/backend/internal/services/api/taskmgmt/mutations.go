package taskmgmt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/ptr"
	"github.com/runwisp/station-backend/internal/util"
)

// ScheduleInput is the nested schedule payload accepted by Create/Update.
type ScheduleInput struct {
	Cron        string
	Timezone    string
	InputValues map[string]string
	Enabled     *bool
}

// TriggerInput is the nested trigger payload (one source-task → many targets).
type TriggerInput struct {
	TargetTaskID string
	Condition    domain.TaskTriggerCondition
}

// CreateTaskInput is the user-facing payload for CreateTask.
type CreateTaskInput struct {
	// RunnerIDs are the runners to create the task on, one copy each.
	RunnerIDs           []string
	Name                string
	Group               string
	Description         string
	Distribution        domain.Distribution
	ConcurrencyLimit    *int
	ConcurrencyBehavior domain.ConcurrencyBehavior
	MaxQueueSize        *int
	RestartPolicy       domain.RestartPolicy
	RetryDelay          *int
	RetryBackoff        *domain.RetryBackoff
	MaxRetries          *int
	Timeout             *int
	WarnAfter           *int
	Env                 map[string]string
	GracefulStop        *int
	LogMaxSize          *int64
	LogOnFull           string
	LogStorage          domain.LogStorage
	Failures            []string
	CatchUp             domain.MissedRunPolicy
	MaxCatchUpRuns      *int
	Jitter              *int
	Kind                domain.TaskKind
	Instances           *int
	Autostart           bool
	RestartDelay        *int
	RestartBackoff      *domain.ServiceRestartBackoff
	BackoffResetAfter   *int
	Priority            *int
	Script              json.RawMessage
	InputDefinition     domain.InputDefinition
	InputValues         domain.InputValues
	Enabled             *bool
	RetentionRuns       *int
	RetentionInterval   *time.Duration
	Schedules           *[]ScheduleInput
	Triggers            *[]TriggerInput
	// Secrets is a patch over the secrets copied from CopySecretsFrom (none
	// without it): the task's secrets on every runner it is created on.
	Secrets map[string]*domain.SecretInput
	// CopySecretsFrom is a task whose secrets the new one starts with (a
	// duplicate); the caller checks the user may edit it.
	CopySecretsFrom string
	// sealed is Secrets with its values sealed, set by CreateTask.
	sealed map[string]*domain.SecretChange
}

// UpdateTaskInput is the patch payload for UpdateTask. Nil pointers leave
// values unchanged. RunnerID, when set, must equal the existing runnerId or
// the update is rejected.
type UpdateTaskInput struct {
	RunnerID            *string
	Name                *string
	Group               *string
	Description         *string
	Distribution        *domain.Distribution
	ConcurrencyLimit    *int
	ConcurrencyBehavior *domain.ConcurrencyBehavior
	MaxQueueSize        *int
	RestartPolicy       *domain.RestartPolicy
	RetryDelay          *int
	RetryBackoff        *domain.RetryBackoff
	MaxRetries          *int
	Timeout             *int
	WarnAfter           *int
	Env                 *map[string]string
	GracefulStop        *int
	LogMaxSize          *int64
	LogOnFull           *string
	LogStorage          *domain.LogStorage
	Failures            *[]string
	CatchUp             *domain.MissedRunPolicy
	MaxCatchUpRuns      *int
	Jitter              *int
	Kind                *domain.TaskKind
	Instances           *int
	Autostart           *bool
	RestartDelay        *int
	RestartBackoff      *domain.ServiceRestartBackoff
	BackoffResetAfter   *int
	Priority            *int
	Script              *json.RawMessage
	InputDefinition     *domain.InputDefinition
	InputValues         *domain.InputValues
	Enabled             *bool
	RetentionRuns       *int
	RetentionInterval   *time.Duration
	Schedules           *[]ScheduleInput
	Triggers            *[]TriggerInput
	// Clear names optional fields to reset to unset (ClearableFields). A nil
	// pointer above means "unchanged", so this is the only way to remove a
	// limit once set. It wins over a value sent for the same field.
	Clear []string
	// Secrets is a patch: a name left out keeps its value (nobody can read
	// it to send it back), a nil entry removes it.
	Secrets map[string]*domain.SecretInput
	// sealed is Secrets with its values sealed, set before the transaction.
	sealed map[string]*domain.SecretChange
	// scriptFromTOML is set by a restore that puts a runwisp.toml task's
	// script back to its file's: Script is then the config reference.
	scriptFromTOML bool
}

// ClearableFields are the optional task fields UpdateTaskInput.Clear can reset,
// keyed by their JSON name.
var ClearableFields = map[string]func(*domain.Task){
	"concurrencyLimit":  func(t *domain.Task) { t.ConcurrencyLimit = nil },
	"maxQueueSize":      func(t *domain.Task) { t.MaxQueueSize = nil },
	"retryDelay":        func(t *domain.Task) { t.RetryDelay = nil },
	"retryBackoff":      func(t *domain.Task) { t.RetryBackoff = nil },
	"maxRetries":        func(t *domain.Task) { t.MaxRetries = nil },
	"timeout":           func(t *domain.Task) { t.Timeout = nil },
	"warnAfter":         func(t *domain.Task) { t.WarnAfter = nil },
	"gracefulStop":      func(t *domain.Task) { t.GracefulStop = nil },
	"logMaxSize":        func(t *domain.Task) { t.LogMaxSize = nil },
	"maxCatchUpRuns":    func(t *domain.Task) { t.MaxCatchUpRuns = nil },
	"jitter":            func(t *domain.Task) { t.Jitter = nil },
	"instances":         func(t *domain.Task) { t.Instances = nil },
	"restartDelay":      func(t *domain.Task) { t.RestartDelay = nil },
	"restartBackoff":    func(t *domain.Task) { t.RestartBackoff = nil },
	"backoffResetAfter": func(t *domain.Task) { t.BackoffResetAfter = nil },
	"retentionRuns":     func(t *domain.Task) { t.RetentionRuns = nil },
	"retentionInterval": func(t *domain.Task) { t.RetentionInterval = nil },
	// Back to the default policy; failures: [] means nothing fails instead.
	"failures": func(t *domain.Task) { t.Failures = nil },
}

// setPtr is ptr.Set for an optional field: it stores a copy, never src itself.
func setPtr[T any](dst **T, src *T) {
	if src != nil {
		*dst = copyPtr(src)
	}
}

// applyTaskPatch produces a new domain.Task with only the supplied fields
// overwritten; runnerId is preserved, updated_at refreshed.
func applyTaskPatch(existing domain.Task, in UpdateTaskInput, now time.Time) domain.Task {
	patched := existing
	ptr.Set(&patched.Name, in.Name)
	ptr.Set(&patched.Group, in.Group)
	ptr.Set(&patched.Description, in.Description)
	ptr.Set(&patched.Distribution, in.Distribution)
	setPtr(&patched.ConcurrencyLimit, in.ConcurrencyLimit)
	ptr.Set(&patched.ConcurrencyBehavior, in.ConcurrencyBehavior)
	setPtr(&patched.MaxQueueSize, in.MaxQueueSize)
	ptr.Set(&patched.RestartPolicy, in.RestartPolicy)
	setPtr(&patched.RetryDelay, in.RetryDelay)
	setPtr(&patched.RetryBackoff, in.RetryBackoff)
	setPtr(&patched.MaxRetries, in.MaxRetries)
	setPtr(&patched.Timeout, in.Timeout)
	setPtr(&patched.WarnAfter, in.WarnAfter)
	ptr.Set(&patched.Env, in.Env)
	setPtr(&patched.GracefulStop, in.GracefulStop)
	setPtr(&patched.LogMaxSize, in.LogMaxSize)
	ptr.Set(&patched.LogOnFull, in.LogOnFull)
	ptr.Set(&patched.LogStorage, in.LogStorage)
	ptr.Set(&patched.Failures, in.Failures)
	ptr.Set(&patched.CatchUp, in.CatchUp)
	setPtr(&patched.MaxCatchUpRuns, in.MaxCatchUpRuns)
	setPtr(&patched.Jitter, in.Jitter)
	ptr.Set(&patched.Kind, in.Kind)
	setPtr(&patched.Instances, in.Instances)
	ptr.Set(&patched.Autostart, in.Autostart)
	setPtr(&patched.RestartDelay, in.RestartDelay)
	setPtr(&patched.RestartBackoff, in.RestartBackoff)
	setPtr(&patched.BackoffResetAfter, in.BackoffResetAfter)
	ptr.Set(&patched.Priority, in.Priority)
	ptr.Set(&patched.Script, in.Script)
	ptr.Set(&patched.InputDefinition, in.InputDefinition)
	ptr.Set(&patched.InputValues, in.InputValues)
	ptr.Set(&patched.Enabled, in.Enabled)
	setPtr(&patched.RetentionRuns, in.RetentionRuns)
	setPtr(&patched.RetentionInterval, in.RetentionInterval)
	// Seed desired_state only when a service still has none (e.g. a task just
	// converted to a service). An operator's existing running/stopped choice is
	// never overwritten by a config edit: desired_state is owned by
	// ControlService, not the task patch.
	if patched.Kind.IsService() && patched.DesiredState == "" {
		patched.DesiredState = initialDesiredState(patched.Kind, patched.Autostart)
	}
	patched.UpdatedAt = now
	for _, f := range in.Clear {
		if reset, ok := ClearableFields[f]; ok {
			reset(&patched)
		}
	}
	return patched
}

// insertSchedules inserts taskID's schedules; fromSDK marks them as declared
// in the runner's runwisp.toml (a tasks sync) rather than in the dashboard.
func insertSchedules(ctx context.Context, tx Repo, taskID string, in []ScheduleInput, fromSDK bool, now time.Time) ([]domain.Schedule, error) {
	out := make([]domain.Schedule, 0, len(in))
	for _, sched := range in {
		inserted, err := tx.InsertSchedule(ctx, newScheduleRow(taskID, sched, fromSDK, now))
		if err != nil {
			return nil, fmt.Errorf("insert schedule: %w", err)
		}
		out = append(out, inserted)
	}
	return out, nil
}

func newScheduleRow(taskID string, sched ScheduleInput, fromSDK bool, now time.Time) domain.Schedule {
	tz := sched.Timezone
	if tz == "" {
		tz = "UTC"
	}
	enabled := true
	if sched.Enabled != nil {
		enabled = *sched.Enabled
	}
	return domain.Schedule{
		ID:          util.NewULID(),
		TaskID:      taskID,
		Cron:        sched.Cron,
		Timezone:    tz,
		Enabled:     enabled,
		InputValues: domain.InputValues(sched.InputValues),
		FromSDK:     fromSDK,
		UpdatedAt:   now,
	}
}

// replaceSchedules reconciles taskID's schedule rows to `in` and reports
// whether anything changed. Rows are matched on cron + timezone and kept in
// place (same id, same next_run_at); only real additions and removals insert
// or delete. It must never delete-and-reinsert the whole set: removing a
// schedule is expensive (DeleteSchedule detaches its history with a scan),
// and re-seeding next_run_at on every daemon tasks.sync could skip a tick.
// fromSDK is insertSchedules'. A sync also marks a kept row it declares that
// predates the marker; a dashboard edit never clears it, so re-saving a synced
// task's unchanged schedules writes nothing.
func replaceSchedules(ctx context.Context, tx Repo, taskID string, in []ScheduleInput, fromSDK bool, now time.Time) ([]domain.Schedule, bool, error) {
	before, err := tx.ListSchedulesByTaskID(ctx, taskID)
	if err != nil {
		return nil, false, fmt.Errorf("list schedules: %w", err)
	}
	keyOf := func(s domain.Schedule) string { return s.Cron + "|" + s.Timezone }
	unmatched := map[string][]domain.Schedule{}
	for _, s := range before {
		unmatched[keyOf(s)] = append(unmatched[keyOf(s)], s)
	}

	out := make([]domain.Schedule, 0, len(in))
	changed := false
	for _, sched := range in {
		want := newScheduleRow(taskID, sched, fromSDK, now)
		k := keyOf(want)
		if len(unmatched[k]) == 0 {
			inserted, err := tx.InsertSchedule(ctx, want)
			if err != nil {
				return nil, false, fmt.Errorf("insert schedule: %w", err)
			}
			out, changed = append(out, inserted), true
			continue
		}
		prev := unmatched[k][0]
		unmatched[k] = unmatched[k][1:]
		mark := fromSDK && !prev.FromSDK
		if prev.Enabled == want.Enabled && maps.Equal(prev.InputValues, want.InputValues) && !mark {
			out = append(out, prev)
			continue
		}
		if prev.Enabled != want.Enabled {
			prev.NextRunAt = nil // re-seed the cron clock from now
		}
		prev.Enabled, prev.InputValues, prev.UpdatedAt = want.Enabled, want.InputValues, now
		prev.FromSDK = prev.FromSDK || fromSDK
		updated, err := tx.UpdateSchedule(ctx, prev)
		if err != nil {
			return nil, false, fmt.Errorf("update schedule: %w", err)
		}
		out, changed = append(out, updated), true
	}
	for _, rest := range unmatched {
		for _, s := range rest {
			if err := tx.DeleteSchedule(ctx, s.ID); err != nil {
				return nil, false, fmt.Errorf("delete schedule: %w", err)
			}
			changed = true
		}
	}
	return out, changed, nil
}

func insertTriggers(ctx context.Context, tx Repo, sourceTaskID string, in []TriggerInput) ([]domain.TaskTrigger, error) {
	out := make([]domain.TaskTrigger, 0, len(in))
	seen := map[string]bool{}
	for _, tr := range in {
		cond := defaultedTriggerCondition(tr.Condition)
		key := tr.TargetTaskID + "|" + string(cond)
		if seen[key] {
			continue
		}
		seen[key] = true
		// A self-trigger is a loop only the chain hop limit ends: on success
		// it reruns the task back to back, on failure it duplicates retries.
		if tr.TargetTaskID == sourceTaskID {
			return nil, ErrSelfTrigger
		}
		target, err := tx.GetTaskByID(ctx, tr.TargetTaskID)
		if err != nil {
			if errors.Is(err, core.ErrNotFound) {
				return nil, fmt.Errorf("%w: %s", ErrUnknownTriggerTarget, tr.TargetTaskID)
			}
			return nil, err
		}
		if target.Kind.IsService() {
			return nil, ErrServiceTriggerTarget
		}
		row := domain.TaskTrigger{
			SourceTaskID: sourceTaskID,
			TargetTaskID: tr.TargetTaskID,
			Condition:    cond,
		}
		if err := tx.InsertTaskTrigger(ctx, row); err != nil {
			return nil, fmt.Errorf("insert task_trigger: %w", err)
		}
		out = append(out, row)
	}
	return out, nil
}
