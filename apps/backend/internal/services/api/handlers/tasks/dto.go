// Package taskshandlers exposes the api module's task endpoints.
package taskshandlers

import (
	"cmp"
	"encoding/json"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/httpx"
	"github.com/runwisp/station-backend/internal/platform/ptr"
	runnershandlers "github.com/runwisp/station-backend/internal/services/api/handlers/runners"
	"github.com/runwisp/station-backend/internal/services/api/taskmgmt"
)

// TaskDTO is the JSON shape returned by every /tasks endpoint (without
// nested schedules/triggers: see TaskWithChildrenDTO).
type TaskDTO struct {
	ID                  string                      `json:"id"`
	RunnerID            string                      `json:"runnerId"`
	Name                string                      `json:"name"`
	DisplayName         string                      `json:"displayName" doc:"the name to show: the compose service of a task imported from a compose file, unless another task on its runner has that service or name; else the name"`
	Group               string                      `json:"group,omitempty"`
	Description         string                      `json:"description,omitempty"`
	Distribution        string                      `json:"distribution"`
	ConcurrencyLimit    *int                        `json:"concurrencyLimit,omitempty"`
	ConcurrencyBehavior string                      `json:"concurrencyBehavior"`
	MaxQueueSize        *int                        `json:"maxQueueSize,omitempty" doc:"cap on queued runs per runner; unset = 1, 0 = unlimited"`
	RestartPolicy       string                      `json:"restartPolicy"`
	RetryDelay          *int                        `json:"retryDelay,omitempty"`
	RetryBackoff        *string                     `json:"retryBackoff,omitempty"`
	MaxRetries          *int                        `json:"maxRetries,omitempty"`
	Timeout             *int                        `json:"timeout,omitempty"`
	WarnAfter           *int                        `json:"warnAfter,omitempty" doc:"one run.long_running notification for a run still going this many milliseconds after it started; the run keeps going"`
	Env                 map[string]string           `json:"env,omitempty" doc:"per-run env overlaid on the run's process env"`
	Secrets             []runnershandlers.SecretDTO `json:"secrets" doc:"the names of the task's secrets, merged like env and never shown: the ones set in Station, then (source toml) the runwisp.toml ones"`
	GracefulStop        *int                        `json:"gracefulStop,omitempty" doc:"SIGTERM→SIGKILL window in milliseconds"`
	LogMaxSize          *int64                      `json:"logMaxSize,omitempty" doc:"per-run log cap in bytes"`
	LogOnFull           string                      `json:"logOnFull,omitempty" enum:"drop_new,drop_old,kill" doc:"log overflow policy"`
	LogStorage          string                      `json:"logStorage" enum:"inherit,archive,stream,runner" doc:"where this task's run logs go: archive (uploaded when the run ends), stream (also uploaded in chunks while it runs, so a runner that dies mid-run still leaves its log), runner (stays on the runner, read on demand), or inherit (the org setting)"`
	Failures            []string                    `json:"failures" nullable:"true" doc:"failure classification in runwisp.toml failures grammar (reason names, exit codes or lo-hi ranges, output:<regex>; bare to replace the built-in default, +/- to adjust it). null uses the built-in default; an empty list means no end counts as failed. On a runwisp.toml task a list is an override, resolved against the built-in default rather than the TOML's list. A runner's [defaults] failures does not apply"` // Nullable, unlike other DTO slices (never []T{} here): null is the default policy, [] means nothing fails.
	CatchUp             string                      `json:"catchUp,omitempty" enum:"latest,all,skip" doc:"missed-cron-tick policy"`
	MaxCatchUpRuns      *int                        `json:"maxCatchUpRuns,omitempty" doc:"cap on catch-up runs when catchUp=all"`
	Jitter              *int                        `json:"jitter,omitempty" doc:"cap on how far a scheduled fire may slip, in milliseconds, to spread tasks sharing a fire time"`
	Kind                string                      `json:"kind" enum:"task,service" doc:"task (scheduled/manual) or service (always-on, daemon-supervised)"`
	Instances           *int                        `json:"instances,omitempty" doc:"for services: desired number of always-running instances"`
	Autostart           bool                        `json:"autostart,omitempty" doc:"for services: bring instances up the moment the service is applied"`
	RestartDelay        *int                        `json:"restartDelay,omitempty" doc:"for services: base backoff before each instance restart, in milliseconds"`
	RestartBackoff      *string                     `json:"restartBackoff,omitempty" enum:"constant,linear,exponential" doc:"for services: restart backoff curve"`
	BackoffResetAfter   *int                        `json:"backoffResetAfter,omitempty" doc:"for services: healthy-run threshold in milliseconds that resets the restart counter"`
	DesiredState        string                      `json:"desiredState,omitempty" enum:"running,stopped" doc:"for services: the Station's durable desired running/stopped state (read-only; set via the service control actions)"`
	Priority            int                         `json:"priority"`
	Script              json.RawMessage             `json:"script,omitempty" doc:"what Station runs. Omitted on a runwisp.toml task that runs the command its TOML defines (see resolvedScript); setting one overrides that command until the override is reset"`
	ResolvedScript      json.RawMessage             `json:"resolvedScript,omitempty" doc:"for a runwisp.toml task: the command its TOML defines, as the runner resolved it. Read-only"`
	Sync                *string                     `json:"sync,omitempty"`
	Source              string                      `json:"source" enum:"toml,station" doc:"toml: declared in the runner's runwisp.toml (cannot be deleted while it is there; fields can be overridden and reset). station: created in Station"`
	OverriddenFields    []string                    `json:"overriddenFields" doc:"for a runwisp.toml task: the fields set Station-side to something other than the TOML value; they keep that value across syncs until reset. Always empty for Station tasks."`
	TOMLValues          map[string]any              `json:"tomlValues,omitempty" doc:"for a runwisp.toml task: the TOML value of each overridden field (the value a reset returns to), keyed and shaped like the task's own fields; schedules is a list of {cron, timezone, enabled}. failures and script are not listed."`
	Enabled             bool                        `json:"enabled"`
	ManualTrigger       bool                        `json:"manualTrigger" doc:"false when runwisp.toml sets manual_trigger = false: Station can't start runs of it or control the service"`
	DeletedAt           *time.Time                  `json:"deletedAt,omitempty" doc:"when the runner's runwisp.toml stopped declaring this task. It sits in the trash: never scheduled or run, revived if the TOML declares it again, deleted for good after the trash grace"`
	InputDefinition     domain.InputDefinition      `json:"inputDefinition,omitempty"`
	InputValues         domain.InputValues          `json:"inputValues,omitempty"`
	RetentionRuns       *int                        `json:"retentionRuns,omitempty"`
	RetentionInterval   *int64                      `json:"retentionInterval,omitempty" doc:"retention age clamp in milliseconds"`
	NextRunAt           *time.Time                  `json:"nextRunAt,omitempty" doc:"soonest enabled scheduled fire time; set when getting one task"`
	NextRunTimezone     string                      `json:"nextRunTimezone,omitempty" doc:"IANA timezone nextRunCron is evaluated in; set when getting one task"`
	NextRunCron         string                      `json:"nextRunCron,omitempty" doc:"cron of the schedule behind nextRunAt; set when getting one task"`
	LastRunStatus       string                      `json:"lastRunStatus,omitempty" doc:"status of the task's newest run; set when getting one task"`
	LastRunAt           *time.Time                  `json:"lastRunAt,omitempty" doc:"start time of the task's newest run, or its creation time when it never started; set when getting one task"`
	LastRunDurationMs   *int64                      `json:"lastRunDurationMs,omitempty" doc:"wall-clock ms of the task's newest run, when both ends exist; set when getting one task"`
	LastExecutionID     string                      `json:"lastRunId,omitempty" doc:"id of the task's newest run; set when getting one task"`
	ServiceStatus       *ServiceStatusDTO           `json:"serviceStatus,omitempty" doc:"a service's live supervisor snapshot; absent when the runner is offline or the service hasn't reported. Set by the list only"`
	UpdatedAt           time.Time                   `json:"updatedAt"`
}

// RunSummary is a task's next and newest run, as the task list and the task
// page show them.
type RunSummary struct {
	NextRunAt         *time.Time `json:"nextRunAt,omitempty" doc:"soonest enabled scheduled fire time"`
	NextRunTimezone   string     `json:"nextRunTimezone,omitempty" doc:"IANA timezone nextRunCron is evaluated in"`
	NextRunCron       string     `json:"nextRunCron,omitempty" doc:"cron of the schedule behind nextRunAt"`
	LastRunStatus     string     `json:"lastRunStatus,omitempty" doc:"status of the task's newest run"`
	LastRunAt         *time.Time `json:"lastRunAt,omitempty" doc:"start time of the task's newest run, or its creation time when it never started"`
	LastRunDurationMs *int64     `json:"lastRunDurationMs,omitempty" doc:"wall-clock ms of the task's newest run, when both ends exist"`
	LastExecutionID   string     `json:"lastRunId,omitempty" doc:"id of the task's newest run"`
}

func toRunSummary(nr *domain.TaskNextRun, lr *domain.TaskLatestRun) RunSummary {
	var out RunSummary
	if nr != nil {
		out.NextRunAt, out.NextRunCron, out.NextRunTimezone = &nr.At, nr.Cron, nr.Timezone
	}
	if lr != nil {
		out.LastRunStatus = string(lr.Status)
		// A run that never started (crashed or still queued) is dated by its
		// creation, so the time belongs to the run the status comes from.
		out.LastRunAt = lr.StartedAt
		if out.LastRunAt == nil && !lr.CreatedAt.IsZero() {
			at := lr.CreatedAt
			out.LastRunAt = &at
		}
		out.LastExecutionID = lr.ExecutionID
		if lr.StartedAt != nil && lr.FinishedAt != nil {
			ms := lr.FinishedAt.Sub(*lr.StartedAt).Milliseconds()
			out.LastRunDurationMs = &ms
		}
	}
	return out
}

// TaskListItemDTO is a task as the task list shows it: no script, env,
// description or settings (get the task for those).
type TaskListItemDTO struct {
	ID            string     `json:"id"`
	RunnerID      string     `json:"runnerId"`
	Name          string     `json:"name"`
	DisplayName   string     `json:"displayName" doc:"the name to show: the compose service of a task imported from a compose file, unless another task on its runner has that service or name; else the name"`
	Group         string     `json:"group,omitempty"`
	Description   string     `json:"description,omitempty"`
	Kind          string     `json:"kind" enum:"task,service"`
	Distribution  string     `json:"distribution"`
	Source        string     `json:"source" enum:"toml,station"`
	Enabled       bool       `json:"enabled"`
	ManualTrigger bool       `json:"manualTrigger" doc:"false when runwisp.toml sets manual_trigger = false: Station can't start runs of it or control the service"`
	DeletedAt     *time.Time `json:"deletedAt,omitempty"`
	DesiredState  string     `json:"desiredState,omitempty" enum:"running,stopped" doc:"for services: the Station's desired running/stopped state"`
	HasParams     bool       `json:"hasParams" doc:"the task declares parameters: Run now asks for their values"`
	NeedsParams   bool       `json:"needsParams" doc:"a required parameter has no value or default, so a run must pass it"`
	RunSummary
	ServiceStatus *ServiceStatusDTO `json:"serviceStatus,omitempty" doc:"a service's live supervisor snapshot; absent when the runner is offline or the service hasn't reported"`
	RunnerOnline  *bool             `json:"runnerOnline,omitempty" doc:"whether the task's runner has a live connection; absent when unknown"`
}

func toTaskListItemDTO(t domain.Task, nr *domain.TaskNextRun, lr *domain.TaskLatestRun) TaskListItemDTO {
	full := toTaskDTO(t)
	return TaskListItemDTO{
		ID: t.ID, RunnerID: t.RunnerID, Name: t.Name, DisplayName: full.DisplayName, Group: t.Group, Description: t.Description,
		Kind: full.Kind, Distribution: full.Distribution, Source: full.Source,
		Enabled: t.Enabled, ManualTrigger: full.ManualTrigger, DeletedAt: full.DeletedAt, DesiredState: full.DesiredState,
		HasParams:   len(t.InputDefinition) > 0,
		NeedsParams: len(t.InputDefinition.MissingRequired(t.InputValues)) > 0,
		RunSummary:  toRunSummary(nr, lr),
	}
}

func toTaskDTO(t domain.Task) TaskDTO {
	var rb *string
	if t.RetryBackoff != nil {
		v := string(*t.RetryBackoff)
		rb = &v
	}
	var retInterval *int64
	if t.RetentionInterval != nil {
		v := t.RetentionInterval.Milliseconds()
		retInterval = &v
	}
	var restartBackoff *string
	if t.RestartBackoff != nil {
		v := string(*t.RestartBackoff)
		restartBackoff = &v
	}
	return TaskDTO{
		Kind:                string(t.Kind),
		Instances:           t.Instances,
		Autostart:           t.Autostart,
		RestartDelay:        t.RestartDelay,
		RestartBackoff:      restartBackoff,
		BackoffResetAfter:   t.BackoffResetAfter,
		DesiredState:        string(t.DesiredState),
		ID:                  t.ID,
		RunnerID:            t.RunnerID,
		Name:                t.Name,
		DisplayName:         cmp.Or(t.DisplayName, t.Name),
		Group:               t.Group,
		Description:         t.Description,
		Distribution:        string(t.Distribution),
		ConcurrencyLimit:    t.ConcurrencyLimit,
		ConcurrencyBehavior: string(t.ConcurrencyBehavior),
		MaxQueueSize:        t.MaxQueueSize,
		RestartPolicy:       string(t.RestartPolicy),
		RetryDelay:          t.RetryDelay,
		RetryBackoff:        rb,
		MaxRetries:          t.MaxRetries,
		Timeout:             t.Timeout,
		WarnAfter:           t.WarnAfter,
		Env:                 t.Env,
		Secrets:             runnershandlers.SecretDTOs(t.Secrets, t.TOMLSecretNames),
		GracefulStop:        t.GracefulStop,
		LogMaxSize:          t.LogMaxSize,
		LogOnFull:           t.LogOnFull,
		LogStorage:          t.LogStorage.API(),
		Failures:            t.Failures,
		CatchUp:             string(t.CatchUp),
		MaxCatchUpRuns:      t.MaxCatchUpRuns,
		Jitter:              t.Jitter,
		Priority:            t.Priority,
		Script:              taskmgmt.StationScript(t),
		ResolvedScript:      t.ResolvedScript,
		Sync:                t.Sync,
		OverriddenFields:    ptr.OrEmpty(t.OverriddenFields),
		TOMLValues:          taskmgmt.TOMLValues(t),
		Enabled:             t.Enabled,
		ManualTrigger:       !t.NoManualTrigger,
		Source:              taskSource(t),
		DeletedAt:           t.DeletedAt,
		InputDefinition:     t.InputDefinition,
		InputValues:         t.InputValues,
		RetentionRuns:       t.RetentionRuns,
		RetentionInterval:   retInterval,
		UpdatedAt:           t.UpdatedAt,
	}
}

// taskSource names where a task is defined: the runner's runwisp.toml or Station.
func taskSource(t domain.Task) string {
	if t.Sync != nil {
		return "toml"
	}
	return "station"
}

// ScheduleDTO mirrors a schedules row.
type ScheduleDTO struct {
	ID          string             `json:"id"`
	TaskID      string             `json:"taskId"`
	Cron        string             `json:"cron"`
	Timezone    string             `json:"timezone"`
	Enabled     bool               `json:"enabled"`
	InputValues domain.InputValues `json:"inputValues,omitempty"`
	FromSDK     bool               `json:"fromSdk"`
	NextRunAt   *time.Time         `json:"nextRunAt,omitempty"`
	UpdatedAt   time.Time          `json:"updatedAt"`
}

func toScheduleDTO(s domain.Schedule) ScheduleDTO {
	return ScheduleDTO{
		ID:          s.ID,
		TaskID:      s.TaskID,
		Cron:        s.Cron,
		Timezone:    s.Timezone,
		Enabled:     s.Enabled,
		InputValues: s.InputValues,
		FromSDK:     s.FromSDK,
		NextRunAt:   s.NextRunAt,
		UpdatedAt:   s.UpdatedAt,
	}
}

// TaskTriggerDTO mirrors a task_triggers row.
type TaskTriggerDTO struct {
	SourceTaskID string `json:"sourceTaskId"`
	TargetTaskID string `json:"targetTaskId"`
	TargetName   string `json:"targetName,omitempty" doc:"runner/name of the target task; set when getting the source task"`
	Condition    string `json:"condition"`
}

func toTriggerDTO(tr domain.TaskTrigger) TaskTriggerDTO {
	return TaskTriggerDTO{
		SourceTaskID: tr.SourceTaskID,
		TargetTaskID: tr.TargetTaskID,
		Condition:    string(tr.Condition),
	}
}

// TaskWithChildrenDTO bundles a task with its nested schedules + triggers.
type TaskWithChildrenDTO struct {
	Task      TaskDTO          `json:"task"`
	Schedules []ScheduleDTO    `json:"schedules"`
	Triggers  []TaskTriggerDTO `json:"triggers"`
}

func toTaskWithChildrenDTO(in taskmgmt.TaskWithChildren) TaskWithChildrenDTO {
	out := TaskWithChildrenDTO{Task: toTaskDTO(in.Task)}
	rs := toRunSummary(in.NextRun, in.LastRun)
	out.Task.NextRunAt, out.Task.NextRunCron, out.Task.NextRunTimezone = rs.NextRunAt, rs.NextRunCron, rs.NextRunTimezone
	out.Task.LastRunStatus, out.Task.LastRunAt, out.Task.LastRunDurationMs, out.Task.LastExecutionID =
		rs.LastRunStatus, rs.LastRunAt, rs.LastRunDurationMs, rs.LastExecutionID
	out.Schedules = httpx.MapSlice(in.Schedules, toScheduleDTO)
	out.Triggers = make([]TaskTriggerDTO, len(in.Triggers))
	for i, tr := range in.Triggers {
		out.Triggers[i] = toTriggerDTO(tr)
		out.Triggers[i].TargetName = in.TargetNames[tr.TargetTaskID]
	}
	return out
}

// ScheduleInputDTO is the nested schedule shape accepted on POST/PATCH.
type ScheduleInputDTO struct {
	Cron        string            `json:"cron"`
	Timezone    string            `json:"timezone,omitempty"`
	InputValues map[string]string `json:"inputValues,omitempty"`
	Enabled     *bool             `json:"enabled,omitempty"`
}

// TriggerInputDTO is the nested trigger shape accepted on POST/PATCH.
type TriggerInputDTO struct {
	TargetTaskID string `json:"targetTaskId"`
	Condition    string `json:"condition,omitempty" enum:"success,failure,always"`
}
