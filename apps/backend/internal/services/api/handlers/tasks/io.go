package taskshandlers

import (
	"encoding/json"
	runnershandlers "github.com/runwisp/station-backend/internal/services/api/handlers/runners"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/pagecursor"
	runshandlers "github.com/runwisp/station-backend/internal/services/api/handlers/runs"
)

// ListTasksInput captures /orgs/{orgId}/tasks.
type ListTasksInput struct {
	OrgID string `path:"orgId"`
	pagecursor.Params
	Sort     string `query:"sort" enum:"group,name,failing" default:"group" doc:"group: grouped tasks first, by group then name; name: by name; failing: tasks whose newest run failed first, then by name (needs runnerId, ascending only)"`
	Dir      string `query:"dir" enum:"asc,desc" default:"asc"`
	Q        string `query:"q" maxLength:"200" doc:"case-insensitive substring of the task's name, runner, group or id"`
	RunnerID string `query:"runnerId" doc:"only tasks of this runner"`
	Group    string `query:"group" maxLength:"100" doc:"only tasks in this group"`
	Kind     string `query:"kind" enum:"task,service" doc:"only tasks, or only services"`
	Status   string `query:"status" enum:"failing,disabled,stopped" doc:"failing: tasks whose newest run failed; disabled: disabled tasks; stopped: services stopped by hand"`
	Deleted  bool   `query:"deleted" doc:"list only trashed tasks (dropped from their runner's runwisp.toml) instead of live ones"`
}

// ListTasksOutput is one page of the task list.
type ListTasksOutput struct {
	Body struct {
		Tasks []TaskListItemDTO `json:"tasks"`
		pagecursor.Page
	}
}

// ListUpcomingInput asks for the org's soonest scheduled fires.
type ListUpcomingInput struct {
	OrgID string `path:"orgId"`
	Limit int    `query:"limit" minimum:"1" maximum:"20" default:"5"`
}

// UpcomingRunDTO is one scheduled fire of an enabled task.
type UpcomingRunDTO struct {
	TaskID      string    `json:"taskId"`
	RunnerID    string    `json:"runnerId"`
	Name        string    `json:"name"`
	DisplayName string    `json:"displayName" doc:"the task's displayName"`
	At          time.Time `json:"at"`
}

// ListUpcomingOutput lists the soonest fires, soonest first.
type ListUpcomingOutput struct {
	Body struct {
		Upcoming []UpcomingRunDTO `json:"upcoming"`
	}
}

// CreateTaskInput captures the orgId path param + JSON body.
type CreateTaskInput struct {
	OrgID string `path:"orgId"`
	Body  struct {
		RunnerIDs           []string                                   `json:"runnerIds" minItems:"1" maxItems:"200" uniqueItems:"true" doc:"the runners to create the task on, one copy each; all or none are created"`
		Name                string                                     `json:"name"                minLength:"1" maxLength:"255" pattern:"\\S" patternDescription:"a name that isn't blank"`
		Group               string                                     `json:"group,omitempty"     maxLength:"100"`
		Description         string                                     `json:"description,omitempty"`
		Distribution        string                                     `json:"distribution,omitempty" enum:"load-balanced,fan-out"`
		ConcurrencyLimit    *int                                       `json:"concurrencyLimit,omitempty" minimum:"0" doc:"0 = unlimited"`
		ConcurrencyBehavior string                                     `json:"concurrencyBehavior,omitempty" enum:"queue,skip,terminate"`
		MaxQueueSize        *int                                       `json:"maxQueueSize,omitempty" minimum:"0" doc:"cap on queued runs per runner; unset = 1, 0 = unlimited"`
		RestartPolicy       string                                     `json:"restartPolicy,omitempty" enum:"never,always,on-failure"`
		RetryDelay          *int                                       `json:"retryDelay,omitempty" minimum:"0"`
		RetryBackoff        *string                                    `json:"retryBackoff,omitempty" enum:"linear,exponential"`
		MaxRetries          *int                                       `json:"maxRetries,omitempty" minimum:"0"`
		Timeout             *int                                       `json:"timeout,omitempty" minimum:"0"`
		WarnAfter           *int                                       `json:"warnAfter,omitempty" minimum:"0" doc:"one run.long_running notification for a run still going this many milliseconds after it started; the run keeps going"`
		Env                 map[string]string                          `json:"env,omitempty"`
		Secrets             map[string]*runnershandlers.SecretInputDTO `json:"secrets,omitempty" doc:"the task's secrets: name to {value} or, after copySecretsFrom, {copyFrom} or null to drop a copied one"`
		CopySecretsFrom     string                                     `json:"copySecretsFrom,omitempty" doc:"a task whose secrets every copy starts with, before secrets applies (duplicating a task); needs tasks.manage.edit on it"`
		GracefulStop        *int                                       `json:"gracefulStop,omitempty" minimum:"0" doc:"SIGTERM→SIGKILL window in milliseconds"`
		LogMaxSize          *int64                                     `json:"logMaxSize,omitempty" minimum:"0" doc:"per-run log cap in bytes"`
		LogOnFull           string                                     `json:"logOnFull,omitempty" enum:"drop_new,drop_old,kill"`
		LogStorage          string                                     `json:"logStorage,omitempty" enum:"inherit,archive,stream,runner" doc:"where this task's run logs go: archive (uploaded when the run ends), stream (also uploaded in chunks while it runs, so a runner that dies mid-run still leaves its log), runner (stays on the runner, read on demand), or inherit (the org setting); omitted means inherit"`
		Failures            []string                                   `json:"failures,omitempty" maxItems:"64" nullable:"true" doc:"failure classification in runwisp.toml failures grammar (reason names, exit codes or lo-hi ranges, output:<regex>; bare to replace the built-in default, +/- to adjust it). Omitted or null uses the built-in default; an empty list means no end counts as failed. On a runwisp.toml task a list is an override, resolved against the built-in default rather than the TOML's list. A runner's [defaults] failures does not apply"`
		CatchUp             string                                     `json:"catchUp,omitempty" enum:"latest,all,skip" doc:"missed-cron-tick policy"`
		MaxCatchUpRuns      *int                                       `json:"maxCatchUpRuns,omitempty" minimum:"1" doc:"cap on catch-up runs when catchUp=all"`
		Jitter              *int                                       `json:"jitter,omitempty" minimum:"0" doc:"cap on how far a scheduled fire may slip, in milliseconds, to spread tasks sharing a fire time"`
		Kind                string                                     `json:"kind" enum:"task,service" doc:"task (scheduled/manual) or service (always-on)"`
		Instances           *int                                       `json:"instances,omitempty" minimum:"1" doc:"for services: desired number of always-running instances"`
		Autostart           *bool                                      `json:"autostart,omitempty" doc:"for services: bring instances up the moment the service is applied"`
		RestartDelay        *int                                       `json:"restartDelay,omitempty" minimum:"0" doc:"for services: base backoff before each instance restart, in milliseconds"`
		RestartBackoff      *string                                    `json:"restartBackoff,omitempty" enum:"constant,linear,exponential" doc:"for services: restart backoff curve"`
		BackoffResetAfter   *int                                       `json:"backoffResetAfter,omitempty" minimum:"0" doc:"for services: healthy-run threshold in milliseconds that resets the restart counter"`
		Priority            *int                                       `json:"priority,omitempty"`
		Script              json.RawMessage                            `json:"script,omitempty"`
		InputDefinition     domain.InputDefinition                     `json:"inputDefinition,omitempty"`
		InputValues         domain.InputValues                         `json:"inputValues,omitempty"`
		Enabled             *bool                                      `json:"enabled,omitempty"`
		RetentionRuns       *int                                       `json:"retentionRuns,omitempty" minimum:"1"`
		RetentionInterval   *int64                                     `json:"retentionInterval,omitempty" minimum:"1" doc:"retention age clamp in milliseconds"`
		Schedules           *[]ScheduleInputDTO                        `json:"schedules,omitempty"`
		Triggers            *[]TriggerInputDTO                         `json:"triggers,omitempty"`
	}
}

// CreateTaskOutput returns the new task's copies, in runnerIds order.
type CreateTaskOutput struct {
	Body struct {
		Tasks []TaskWithChildrenDTO `json:"tasks"`
	}
}

// TaskPathInput captures /orgs/{orgId}/tasks/{taskId}.
type TaskPathInput struct {
	OrgID  string `path:"orgId"`
	TaskID string `path:"taskId"`
}

// GetTaskOutput returns a single task with its children.
type GetTaskOutput struct {
	Body struct {
		Task TaskWithChildrenDTO `json:"task"`
	}
}

// UpdateTaskInput captures the orgId/taskId path params + JSON body.
type UpdateTaskInput struct {
	OrgID  string `path:"orgId"`
	TaskID string `path:"taskId"`
	Body   UpdateTaskBody
}

// UpdateTaskBody is a task update: omitted fields stay as they are.
type UpdateTaskBody struct {
	RunnerID            *string                                    `json:"runnerId,omitempty"`
	Name                *string                                    `json:"name,omitempty"      minLength:"1" maxLength:"255" pattern:"\\S" patternDescription:"a name that isn't blank"`
	Group               *string                                    `json:"group,omitempty"     maxLength:"100"`
	Description         *string                                    `json:"description,omitempty"`
	Distribution        *string                                    `json:"distribution,omitempty" enum:"load-balanced,fan-out"`
	ConcurrencyLimit    *int                                       `json:"concurrencyLimit,omitempty" minimum:"0" doc:"0 = unlimited"`
	ConcurrencyBehavior *string                                    `json:"concurrencyBehavior,omitempty" enum:"queue,skip,terminate"`
	MaxQueueSize        *int                                       `json:"maxQueueSize,omitempty" minimum:"0" doc:"cap on queued runs per runner; unset = 1, 0 = unlimited"`
	RestartPolicy       *string                                    `json:"restartPolicy,omitempty" enum:"never,always,on-failure"`
	RetryDelay          *int                                       `json:"retryDelay,omitempty" minimum:"0"`
	RetryBackoff        *string                                    `json:"retryBackoff,omitempty" enum:"linear,exponential"`
	MaxRetries          *int                                       `json:"maxRetries,omitempty" minimum:"0"`
	Timeout             *int                                       `json:"timeout,omitempty" minimum:"0"`
	WarnAfter           *int                                       `json:"warnAfter,omitempty" minimum:"0" doc:"one run.long_running notification for a run still going this many milliseconds after it started; the run keeps going"`
	Env                 *map[string]string                         `json:"env,omitempty"`
	Secrets             map[string]*runnershandlers.SecretInputDTO `json:"secrets,omitempty" doc:"patches the task's secrets: a name left out keeps its value, null removes it, {copyFrom} takes another of its secrets' value (a rename)"`
	GracefulStop        *int                                       `json:"gracefulStop,omitempty" minimum:"0" doc:"SIGTERM→SIGKILL window in milliseconds"`
	LogMaxSize          *int64                                     `json:"logMaxSize,omitempty" minimum:"0" doc:"per-run log cap in bytes"`
	LogOnFull           *string                                    `json:"logOnFull,omitempty" enum:"drop_new,drop_old,kill"`
	LogStorage          *string                                    `json:"logStorage,omitempty" enum:"inherit,archive,stream,runner" doc:"where this task's run logs go: archive (uploaded when the run ends), stream (also uploaded in chunks while it runs, so a runner that dies mid-run still leaves its log), runner (stays on the runner, read on demand), or inherit (the org setting)"`
	Failures            *[]string                                  `json:"failures,omitempty" maxItems:"64" doc:"failure classification in runwisp.toml failures grammar (reason names, exit codes or lo-hi ranges, output:<regex>; bare to replace the built-in default, +/- to adjust it). Omitted leaves it unchanged; an empty list means no end counts as failed; clear: [failures] resets it to the built-in default. On a runwisp.toml task a list is an override, resolved against the built-in default rather than the TOML's list. A runner's [defaults] failures does not apply"`
	CatchUp             *string                                    `json:"catchUp,omitempty" enum:"latest,all,skip" doc:"missed-cron-tick policy"`
	MaxCatchUpRuns      *int                                       `json:"maxCatchUpRuns,omitempty" minimum:"1" doc:"cap on catch-up runs when catchUp=all"`
	Jitter              *int                                       `json:"jitter,omitempty" minimum:"0" doc:"cap on how far a scheduled fire may slip, in milliseconds, to spread tasks sharing a fire time"`
	Kind                *string                                    `json:"kind,omitempty" enum:"task,service" doc:"task (scheduled/manual) or service (always-on)"`
	Instances           *int                                       `json:"instances,omitempty" minimum:"1" doc:"for services: desired number of always-running instances"`
	Autostart           *bool                                      `json:"autostart,omitempty" doc:"for services: bring instances up the moment the service is applied"`
	RestartDelay        *int                                       `json:"restartDelay,omitempty" minimum:"0" doc:"for services: base backoff before each instance restart, in milliseconds"`
	RestartBackoff      *string                                    `json:"restartBackoff,omitempty" enum:"constant,linear,exponential" doc:"for services: restart backoff curve"`
	BackoffResetAfter   *int                                       `json:"backoffResetAfter,omitempty" minimum:"0" doc:"for services: healthy-run threshold in milliseconds that resets the restart counter"`
	Priority            *int                                       `json:"priority,omitempty"`
	Script              *json.RawMessage                           `json:"script,omitempty"`
	InputDefinition     *domain.InputDefinition                    `json:"inputDefinition,omitempty"`
	InputValues         *domain.InputValues                        `json:"inputValues,omitempty"`
	Enabled             *bool                                      `json:"enabled,omitempty"`
	RetentionRuns       *int                                       `json:"retentionRuns,omitempty" minimum:"1"`
	RetentionInterval   *int64                                     `json:"retentionInterval,omitempty" minimum:"1" doc:"retention age clamp in milliseconds"`
	Schedules           *[]ScheduleInputDTO                        `json:"schedules,omitempty"`
	Triggers            *[]TriggerInputDTO                         `json:"triggers,omitempty"`
	Clear               []string                                   `json:"clear,omitempty" enum:"concurrencyLimit,maxQueueSize,retryDelay,retryBackoff,maxRetries,timeout,warnAfter,gracefulStop,logMaxSize,maxCatchUpRuns,jitter,instances,restartDelay,restartBackoff,backoffResetAfter,retentionRuns,retentionInterval,failures" doc:"optional fields to reset to unset (an omitted field is left unchanged); wins over a value sent for the same field"`
}

// UpdateTaskOutput returns the updated task with its children.
type UpdateTaskOutput struct {
	Body struct {
		Task TaskWithChildrenDTO `json:"task"`
	}
}

// DeleteTaskInput is identical to TaskPathInput.
type DeleteTaskInput = TaskPathInput

// DeleteTaskOutput is empty (204).
type DeleteTaskOutput struct{}

// ListTaskRunsInput captures /orgs/{orgId}/tasks/{taskId}/runs.
type ListTaskRunsInput struct {
	OrgID  string `path:"orgId"`
	TaskID string `path:"taskId"`
	runshandlers.RunListParams
	Deleted bool   `query:"deleted" doc:"show only soft-deleted (trashed) runs instead of live ones"`
	Around  string `query:"around" maxLength:"64" doc:"a run id: answer the runs around it instead of a page, up to limit/2 on each side, newest first; filters, sort and after are ignored"`
}

// ListTaskRunsOutput is one page of the task's runs.
type ListTaskRunsOutput struct {
	Body struct {
		runshandlers.RunListPage
		ReachesFirst bool `json:"reachesFirst,omitempty" doc:"around only: the runs go back to the task's first run"`
	}
}

// GetTaskExecutionInput captures /orgs/{orgId}/tasks/{taskId}/runs/{runId}.
type GetTaskRunInput struct {
	OrgID       string `path:"orgId"`
	TaskID      string `path:"taskId"`
	ExecutionID string `path:"runId"`
}

// GetTaskExecutionOutput returns the single execution row.
type GetTaskRunOutput struct {
	Body struct {
		Execution runshandlers.RunDTO `json:"run"`
	}
}

// ClearOverridesInput reverts sticky per-field overrides on a TOML-synced task.
// An empty or omitted fields list reverts every overridden field; otherwise only
// the listed keys (the same vocabulary as TaskDTO.overriddenFields) are dropped.
type ClearOverridesInput struct {
	OrgID  string `path:"orgId"`
	TaskID string `path:"taskId"`
	Body   struct {
		Fields []string `json:"fields,omitempty" doc:"override field keys to revert; empty reverts all"`
	}
}

// ClearOverridesOutput returns the task with its children after the override
// markers are dropped, matching the update response so the dashboard refreshes
// one shape. The field values are unchanged until the daemon's next sync.
type ClearOverridesOutput struct {
	Body struct {
		Task TaskWithChildrenDTO `json:"task"`
	}
}
