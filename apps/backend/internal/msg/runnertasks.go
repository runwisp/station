package msg

import "encoding/json"

// RunnerTasksSyncRequest is Hub → API request-reply (TopicReqRunnerTasksSync):
// the daemon's whole task catalog from its tasks:sync, for the runner whose
// connection sent it. Hash identifies the catalog; the API stores it, and a
// later hello naming the same hash skips the sync (RunnerTasksHashRequest).
type RunnerTasksSyncRequest struct {
	OrgID    string       `json:"orgId"`
	RunnerID string       `json:"runnerId"`
	Hash     string       `json:"hash"`
	Tasks    []RunnerTask `json:"tasks"`
	// LeftOut names the catalog's tasks the hub couldn't read (a spec type
	// this station doesn't know): not synced, and not removed either.
	LeftOut []string `json:"leftOut,omitempty"`
}

// RunnerTasksSyncReply is the sync's outcome. Removed counts the tasks the
// sync trashed (the daemon no longer has them). Code (a daemon protocol error
// code) and Error are set when the sync was refused.
type RunnerTasksSyncReply struct {
	Added   int    `json:"added"`
	Updated int    `json:"updated"`
	Removed int    `json:"removed"`
	Total   int    `json:"total"`
	Code    string `json:"code,omitempty"`
	Error   string `json:"error,omitempty"`
}

// RunnerTasksHashRequest is Hub → API request-reply
// (TopicReqRunnerTasksHash): does the station already hold the catalog with
// this hash for the runner? Asked once per connection, from its hello.
type RunnerTasksHashRequest struct {
	OrgID    string `json:"orgId"`
	RunnerID string `json:"runnerId"`
	Hash     string `json:"hash"`
}

// RunnerTasksHashReply answers RunnerTasksHashRequest.
type RunnerTasksHashReply struct {
	Known bool `json:"known"`
}

// RunnerTask is one task of a daemon's catalog, flattened from the daemon
// protocol (which only Hub may import). Durations are milliseconds; a nil
// pointer or an empty string is "not set". Script is the task's runnable
// definition (the protocol's execution spec, discriminated by `type`).
type RunnerTask struct {
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	Group string `json:"group,omitempty"`
	// ComposeService is the compose service the daemon imported the task
	// from, when it came from a [compose.<alias>] block.
	ComposeService string          `json:"composeService,omitempty"`
	Description    string          `json:"description,omitempty"`
	Enabled        bool            `json:"enabled"`
	Script         json.RawMessage `json:"script"`
	Timeout        *int            `json:"timeout,omitempty"`
	// WarnAfter is runwisp.toml's warn_after in ms. No daemon syncs it yet, so
	// the hub leaves it nil.
	WarnAfter *int              `json:"warnAfter,omitempty"`
	Env       map[string]string `json:"env,omitempty"`
	// SecretNames are the names of the task's runwisp.toml secrets (never
	// their values), sorted.
	SecretNames   []string `json:"secretNames,omitempty"`
	GracefulStop  *int     `json:"gracefulStop,omitempty"`
	LogMaxSize    *int64   `json:"logMaxSize,omitempty"`
	LogOnFull     string   `json:"logOnFull,omitempty"`
	MaxConcurrent *int     `json:"maxConcurrent,omitempty"`
	OnOverlap     string   `json:"onOverlap,omitempty"`
	RestartPolicy string   `json:"restartPolicy,omitempty"`
	MaxRetries    *int     `json:"maxRetries,omitempty"`
	// ManualTrigger false: the daemon refuses station-started runs and
	// service control for the task. nil = true.
	ManualTrigger  *bool                `json:"manualTrigger,omitempty"`
	RetryDelay     *int                 `json:"retryDelay,omitempty"`
	RetryBackoff   string               `json:"retryBackoff,omitempty"`
	Schedules      []RunnerTaskSchedule `json:"schedules,omitempty"`
	Jitter         *int                 `json:"jitter,omitempty"`
	CatchUp        string               `json:"catchUp,omitempty"`
	MaxCatchUpRuns *int                 `json:"maxCatchUpRuns,omitempty"`
	// Params are the task's parameters in declaration order.
	Params []RunnerTaskParam `json:"params,omitempty"`
	// Service settings, set when Kind is "service".
	Instances         *int   `json:"instances,omitempty"`
	Autostart         *bool  `json:"autostart,omitempty"`
	RestartDelay      *int   `json:"restartDelay,omitempty"`
	RestartBackoff    string `json:"restartBackoff,omitempty"`
	BackoffResetAfter *int   `json:"backoffResetAfter,omitempty"`
}

// RunnerTaskSchedule is one cron schedule of a RunnerTask.
type RunnerTaskSchedule struct {
	Cron     string `json:"cron"`
	Timezone string `json:"timezone,omitempty"`
	Enabled  bool   `json:"enabled"`
}

// RunnerTaskParam is one input parameter of a RunnerTask, or of a dispatch
// whose spec is not the daemon's own task (ExecutionDispatchCmd.Params).
type RunnerTaskParam struct {
	Key         string   `json:"key"`
	Kind        string   `json:"kind,omitempty"`
	Type        string   `json:"type,omitempty"`
	Required    bool     `json:"required,omitempty"`
	Default     *string  `json:"default,omitempty"`
	Choices     []string `json:"choices,omitempty"`
	AllowCustom bool     `json:"allowCustom,omitempty"`
	Description string   `json:"description,omitempty"`
}
