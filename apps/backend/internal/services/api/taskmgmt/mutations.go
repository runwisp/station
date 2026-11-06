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
	RunnerID            string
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
}

// applyTaskPatch produces a new domain.Task with only the supplied fields
// overwritten; runnerId is preserved, updated_at refreshed.
func applyTaskPatch(existing domain.Task, in UpdateTaskInput, now time.Time) domain.Task {
	patched := existing
	if in.Name != nil {
		patched.Name = *in.Name
	}
	if in.Group != nil {
		patched.Group = *in.Group
	}
	if in.Description != nil {
		patched.Description = *in.Description
	}
	if in.Distribution != nil {
		patched.Distribution = *in.Distribution
	}
	if in.ConcurrencyLimit != nil {
		patched.ConcurrencyLimit = copyPtr(in.ConcurrencyLimit)
	}
	if in.ConcurrencyBehavior != nil {
		patched.ConcurrencyBehavior = *in.ConcurrencyBehavior
	}
	if in.MaxQueueSize != nil {
		patched.MaxQueueSize = copyPtr(in.MaxQueueSize)
	}
	if in.RestartPolicy != nil {
		patched.RestartPolicy = *in.RestartPolicy
	}
	if in.RetryDelay != nil {
		patched.RetryDelay = copyPtr(in.RetryDelay)
	}
	if in.RetryBackoff != nil {
		patched.RetryBackoff = copyPtr(in.RetryBackoff)
	}
	if in.MaxRetries != nil {
		patched.MaxRetries = copyPtr(in.MaxRetries)
	}
	if in.Timeout != nil {
		patched.Timeout = copyPtr(in.Timeout)
	}
	if in.Env != nil {
		patched.Env = *in.Env
	}
	if in.GracefulStop != nil {
		patched.GracefulStop = copyPtr(in.GracefulStop)
	}
	if in.LogMaxSize != nil {
		v := *in.LogMaxSize
		patched.LogMaxSize = &v
	}
	if in.LogOnFull != nil {
		patched.LogOnFull = *in.LogOnFull
	}
	if in.LogStorage != nil {
		patched.LogStorage = *in.LogStorage
	}
	if in.Failures != nil {
		patched.Failures = *in.Failures
	}
	if in.CatchUp != nil {
		patched.CatchUp = *in.CatchUp
	}
	if in.MaxCatchUpRuns != nil {
		patched.MaxCatchUpRuns = copyPtr(in.MaxCatchUpRuns)
	}
	if in.Jitter != nil {
		patched.Jitter = copyPtr(in.Jitter)
	}
	if in.Kind != nil {
		patched.Kind = *in.Kind
	}
	if in.Instances != nil {
		patched.Instances = copyPtr(in.Instances)
	}
	if in.Autostart != nil {
		patched.Autostart = *in.Autostart
	}
	if in.RestartDelay != nil {
		patched.RestartDelay = copyPtr(in.RestartDelay)
	}
	if in.RestartBackoff != nil {
		v := *in.RestartBackoff
		patched.RestartBackoff = &v
	}
	if in.BackoffResetAfter != nil {
		patched.BackoffResetAfter = copyPtr(in.BackoffResetAfter)
	}
	if in.Priority != nil {
		patched.Priority = *in.Priority
	}
	if in.Script != nil {
		patched.Script = *in.Script
	}
	if in.InputDefinition != nil {
		patched.InputDefinition = *in.InputDefinition
	}
	if in.InputValues != nil {
		patched.InputValues = *in.InputValues
	}
	if in.Enabled != nil {
		patched.Enabled = *in.Enabled
	}
	if in.RetentionRuns != nil {
		patched.RetentionRuns = copyPtr(in.RetentionRuns)
	}
	if in.RetentionInterval != nil {
		v := *in.RetentionInterval
		patched.RetentionInterval = &v
	}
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

