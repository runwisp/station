package msg

import (
	"encoding/json"

	"github.com/runwisp/station-backend/internal/domain"
)

// ServiceCmd is one command on TopicServiceCmd: Apply or Control.
type ServiceCmd struct {
	Apply   *ServiceApplyCmd   `json:"apply,omitempty"`
	Control *ServiceControlCmd `json:"control,omitempty"`
}

// ServiceApplyCmd is the API → Hub request to declare (or update) an always-on
// service on a runner's daemon. Hub sends it as a service:apply command to
// the runner's daemons if the runner is connected and logs a refusal. There is
// no reply; an offline runner is a silent no-op (the service is re-applied on
// the runner's next reconnect via the reconcile-on-connect path).
//
// The fields are flat (not the daemon protocol Service struct) because the msg
// package must not import internal/protocol/daemon (depguard); the Hub
// forwarder, which may import both, maps these onto the daemon frame. All knobs
// past Instances are optional: nil or empty leaves the daemon default in
// place. Backoff/GracefulStop/BackoffResetAfter are milliseconds.
type ServiceApplyCmd struct {
	OrgID    string `json:"orgId"`
	RunnerID string `json:"runnerId"`
	// ConnectionID, when set, limits the command to that one daemon: the
	// reconnect reconcile re-declares services to the daemon that just
	// connected, not to the runner's others. Empty reaches every daemon.
	ConnectionID string `json:"connectionId,omitempty"`
	// Service is the service the command declares or overrides.
	Service   domain.ServiceRef `json:"service"`
	Script    json.RawMessage   `json:"script"`
	Instances int               `json:"instances"`
	// Running is the desired state: true starts the instances, false stops them.
	Running        bool   `json:"running,omitempty"`
	RestartDelay   *int   `json:"restartDelay,omitempty"`
	RestartBackoff string `json:"restartBackoff,omitempty"`
	// RestartPolicy is domain.RestartPolicy; empty keeps the daemon's
	// default (the TOML's policy, else always).
	RestartPolicy     string            `json:"restartPolicy,omitempty"`
	BackoffResetAfter *int              `json:"backoffResetAfter,omitempty"`
	Env               map[string]string `json:"env"` // nil = the task's own; empty clears it
	// Secrets are the service's secrets, opened: plaintext values on the
	// in-process bus only, sent to the daemon as options.secrets (it redacts
	// them from the service's output). SecretsUnreadable names the secrets that
	// didn't open (the auth secret changed); the hub refuses such an apply
	// rather than start the service without them.
	Secrets           map[string]string `json:"secrets,omitempty"`
	SecretsUnreadable []string          `json:"secretsUnreadable,omitempty"`
	GracefulStop      *int              `json:"gracefulStop,omitempty"`
	LogMaxSize        *int64            `json:"logMaxSize,omitempty"`
	LogOnFull         string            `json:"logOnFull,omitempty"`
	Failures          []string          `json:"failures,omitzero"` // as ExecutionDispatchCmd.Failures: [] must survive
	// LogStorage is the service's resolved log storage mode: stream makes
	// its runs stream their logs to the station.
	LogStorage domain.LogStorage `json:"logStorage,omitempty"`
}

// ServiceStatusEvent is Hub's live broadcast of a service's latest supervisor
// snapshot, published on events.service.{orgID}.status right after the registry
// write. The API fans it to dashboard SSE viewers watching the task. This is
// the same "write the registry + publish for SSE" split the execution path uses;
// the registry remains the cold-start/replay source (the SSE handler seeds from
// the GET snapshot, then applies these patches).
//
// Best-effort, NOT queued: a dropped frame just means the panel
// refreshes on the viewer's next reload: the registry snapshot is the system of
// record. Fields mirror the REST ServiceStatusDTO (flat, no domain import) so
// the dashboard can apply a frame without a second shape.
type ServiceStatusEvent struct {
	OrgID            string                 `json:"orgId"`
	RunnerID         string                 `json:"runnerId"`
	TaskID           string                 `json:"taskId"`
	State            string                 `json:"state"`
	DesiredInstances int                    `json:"desiredInstances"`
	RunningInstances int                    `json:"runningInstances"`
	Instances        []ServiceInstanceState `json:"instances"`
	ReportedAt       int64                  `json:"reportedAt"` // unix ms
}

// ServiceInstanceState is one supervised instance's reported state, flattened
// for the SSE payload. LastExitCode is nil until the instance has exited on
// its own; LastSignal names the signal that killed it instead.
type ServiceInstanceState struct {
	Index        int    `json:"index"`
	State        string `json:"state"`
	PID          int    `json:"pid"`
	StartedAt    int64  `json:"startedAt,omitempty"` // unix ms, 0 if never started
	RestartCount int    `json:"restartCount"`
	StartFails   *int   `json:"startFails,omitempty"`
	LastExitCode *int   `json:"lastExitCode,omitempty"`
	LastSignal   string `json:"lastSignal,omitempty"`
	Daemon       string `json:"daemon,omitempty"`
	// RunID is the instance's current or latest run.
	RunID string `json:"runId,omitempty"`
}

// NewServiceStatusEvent flattens a domain snapshot onto the wire payload
// (unix-ms timestamps, no domain types) the SSE broker fans to viewers.
func NewServiceStatusEvent(orgID, runnerID string, st domain.ServiceStatus) ServiceStatusEvent {
	instances := make([]ServiceInstanceState, len(st.Instances))
	for i, in := range st.Instances {
		var startedAt int64
		if in.StartedAt != nil {
			startedAt = in.StartedAt.UnixMilli()
		}
		instances[i] = ServiceInstanceState{
			Index:        in.Index,
			State:        string(in.State),
			PID:          in.PID,
			StartedAt:    startedAt,
			RestartCount: in.RestartCount,
			StartFails:   in.StartFails,
			LastExitCode: in.LastExitCode,
			LastSignal:   in.LastSignal,
			Daemon:       in.Daemon,
			RunID:        in.ExecutionID,
		}
	}
	return ServiceStatusEvent{
		OrgID:            orgID,
		RunnerID:         runnerID,
		TaskID:           st.TaskID,
		State:            string(st.State),
		DesiredInstances: st.DesiredInstances,
		RunningInstances: st.RunningInstances,
		Instances:        instances,
		ReportedAt:       st.ReportedAt.UnixMilli(),
	}
}

// ServiceControlCmd is the API → Hub request to start, stop, restart or remove
// an already-applied service. Action is "start" | "stop" | "restart" |
// "remove"; "remove" (the service was deleted) becomes service:remove, the
// rest service:control. Published on TopicServiceCmd it is sent the way
// ServiceApplyCmd is; as a TopicReqServiceControl request Hub answers with a
// DaemonResultsReply, one result per daemon addressed.
type ServiceControlCmd struct {
	OrgID    string `json:"orgId"`
	RunnerID string `json:"runnerId"`
	// ConnectionID limits the command to one daemon, as on ServiceApplyCmd.
	ConnectionID string            `json:"connectionId,omitempty"`
	Service      domain.ServiceRef `json:"service"`
	Action       string            `json:"action"`
}

// ServiceAlertEvent is Hub's one-shot signal that a service moved INTO the
// daemon supervisor's `fatal` (restarts exhausted) or `degraded` state, State
// saying which, published on events.service.{orgID}.alert. Hub detects the
// transition against the previous reported state of the service (on that
// connection), so it fires once per transition rather than on every status
// the daemon sends. State `running` is the all-clear: the service runs again
// after one of those alerted on that connection. The scheduler turns it
// into a service.fatal, service.degraded or service.recovered notification.
// Best-effort core publish: a dropped event loses one alert, never state.
type ServiceAlertEvent struct {
	OrgID        string            `json:"orgId"`
	RunnerID     string            `json:"runnerId"`
	Service      domain.ServiceRef `json:"service"`
	State        string            `json:"state"` // "fatal", "degraded" or "running"
	LastExitCode *int              `json:"lastExitCode,omitempty"`
	LastSignal   string            `json:"lastSignal,omitempty"`
	At           int64             `json:"at"` // unix ms
}
