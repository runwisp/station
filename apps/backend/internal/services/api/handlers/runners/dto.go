// Package runnershandlers exposes the api module's runner endpoints.
package runnershandlers

import (
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/pagecursor"
	"github.com/runwisp/station-backend/internal/platform/ptr"
	runshandlers "github.com/runwisp/station-backend/internal/services/api/handlers/runs"
)

// RunnerDTO is the JSON shape returned by every /runners endpoint.
type RunnerDTO struct {
	ID               string            `json:"id"`
	Enabled          bool              `json:"enabled"`
	ConcurrencyLimit *int              `json:"concurrencyLimit,omitempty"`
	TaskNames        []string          `json:"taskNames"`
	UpdatedAt        time.Time         `json:"updatedAt"`
	StationDispatch  *bool             `json:"stationDispatch,omitempty" doc:"whether the runner's daemon runs Station-authored tasks (RUNWISP_ALLOW=station-dispatch), from its newest connection; absent until it has connected"`
	Capabilities     *CapabilitiesDTO  `json:"capabilities,omitempty" doc:"execution backends the newest connection advertised; absent until the runner has connected"`
	LastSeenAt       *time.Time        `json:"lastSeenAt,omitempty" doc:"when the newest connection closed (opened, while still open); absent until the runner has connected"`
	TokenExpiresAt   *time.Time        `json:"tokenExpiresAt,omitempty" doc:"when the runner's first still-valid token expires; absent without one"`
	CloseReason      string            `json:"closeReason,omitempty" enum:"stopped,heartbeat-lost,token-expired,token-revoked,lost" doc:"why the newest connection closed, on the runner's own endpoint: its daemon stopped, its heartbeat stopped, its token expired or was revoked, or the connection was lost; absent while it is open or when unknown"`
	ExpiredTokenAt   *time.Time        `json:"expiredTokenAt,omitempty" doc:"when a daemon last tried to connect with an expired token of the runner, if since lastSeenAt, on the runner's own endpoint"`
	Env              map[string]string `json:"env,omitempty" doc:"the runner's variables, merged under the env of each task whose env Station supplies (the task's own variables win); on the runner's own endpoint"`
	Secrets          []SecretDTO       `json:"secrets,omitempty" doc:"the names of the runner's secrets, merged like env and never shown; on the runner's own endpoint"`
}

// closeReason maps the hub's reason a connection closed to the few the
// dashboard tells apart.
func closeReason(reason string) string {
	switch reason {
	case "":
		return ""
	case msg.DisconnectReasonGoodbye, msg.DisconnectReasonClientClosed:
		return "stopped"
	case msg.DisconnectReasonPingTimeout:
		return "heartbeat-lost"
	case msg.DisconnectReasonTokenExpired:
		return "token-expired"
	case msg.DisconnectReasonTokenRevoked:
		return "token-revoked"
	}
	return "lost"
}

// RunnerListItemDTO is a runner as the runners list shows it: the runner,
// its live state from the registry, and how many tasks target it.
type RunnerListItemDTO struct {
	RunnerDTO
	System            *SystemStatsDTO `json:"system,omitempty" doc:"latest host snapshot of the runner's newest live connection; absent while offline or when its daemon reports none"`
	TaskCount         int             `json:"taskCount" doc:"live (not trashed) tasks that target the runner"`
	QueuedRuns        int             `json:"queuedRuns" doc:"runs waiting to be sent to the runner"`
	ActiveConnections int             `json:"activeConnections" doc:"daemons connected right now"`
	Version           *string         `json:"version,omitempty" doc:"daemon version of a live connection; absent while offline"`
	LastHeartbeat     *time.Time      `json:"lastHeartbeat,omitempty" doc:"newest live heartbeat; absent while offline"`
}

func (d *RunnerListItemDTO) setLive(conns []domain.RunnerConnection) {
	d.ActiveConnections = len(conns)
	for _, c := range conns {
		if c.AgentVersion != nil && *c.AgentVersion != "" {
			d.Version = c.AgentVersion
		}
		if d.LastHeartbeat == nil || c.LastHeartbeat.After(*d.LastHeartbeat) {
			beat := c.LastHeartbeat
			d.LastHeartbeat = &beat
		}
	}
}

// RunnerTasksDTO sums up the runner's live tasks, for its page.
type RunnerTasksDTO struct {
	Total           int `json:"total"`
	Disabled        int `json:"disabled"`
	Failing         int `json:"failing" doc:"tasks whose newest run failed"`
	RunningServices int `json:"runningServices" doc:"services with an instance up, from the live registry"`
	Queued          int `json:"queued" doc:"runs waiting to be sent to the runner"`
}

// BackendCapabilityDTO is one execution backend a daemon advertised.
type BackendCapabilityDTO struct {
	Available bool    `json:"available"`
	Reason    *string `json:"reason,omitempty"`
}

// CapabilitiesDTO is the set of execution backends a daemon advertised.
type CapabilitiesDTO struct {
	Shell     BackendCapabilityDTO `json:"shell"`
	Container BackendCapabilityDTO `json:"container"`
	HTTP      BackendCapabilityDTO `json:"http"`
	Config    BackendCapabilityDTO `json:"config"`
	// Compose is absent for runners that don't report it.
	Compose *BackendCapabilityDTO `json:"compose,omitempty"`
	// Secrets is absent for capabilities recorded before it was.
	Secrets *BackendCapabilityDTO `json:"secrets,omitempty" doc:"whether the daemon takes secrets (exec.secrets, daemon 1.14.0 or newer)"`
}

func toCapabilitiesDTO(c *domain.RunnerCapabilities) *CapabilitiesDTO {
	if c == nil {
		return nil
	}
	b := func(x domain.BackendCapability) BackendCapabilityDTO {
		return BackendCapabilityDTO{Available: x.Available, Reason: x.Reason}
	}
	out := &CapabilitiesDTO{Shell: b(c.Shell), Container: b(c.Container), HTTP: b(c.HTTP), Config: b(c.Config)}
	if c.Compose != nil {
		compose := b(*c.Compose)
		out.Compose = &compose
	}
	if c.Secrets != nil {
		secrets := b(*c.Secrets)
		out.Secrets = &secrets
	}
	return out
}

func toRunnerDTO(r domain.Runner) RunnerDTO {
	return RunnerDTO{
		ID:               r.ID,
		Enabled:          r.Enabled,
		ConcurrencyLimit: r.ConcurrencyLimit,
		TaskNames:        ptr.OrEmpty(r.TaskNames),
		UpdatedAt:        r.UpdatedAt,
		StationDispatch:  r.StationDispatch,
		Capabilities:     toCapabilitiesDTO(r.Capabilities),
		LastSeenAt:       r.LastSeenAt,
		TokenExpiresAt:   r.TokenExpiresAt,
		CloseReason:      closeReason(r.LastCloseReason),
		ExpiredTokenAt:   r.ExpiredTokenAt,
	}
}

// RunnerConnectionDTO mirrors a runner_connections audit row.
type RunnerConnectionDTO struct {
	ID                string           `json:"id"`
	RunnerID          string           `json:"runnerId"`
	Fingerprint       *string          `json:"fingerprint,omitempty"`
	AgentVersion      *string          `json:"agentVersion,omitempty"`
	IP                *string          `json:"ip,omitempty"`
	ConcurrencyLimit  *int             `json:"concurrencyLimit,omitempty"`
	ConnectedAt       time.Time        `json:"connectedAt"`
	DisconnectedAt    *time.Time       `json:"disconnectedAt,omitempty"`
	LastHeartbeat     time.Time        `json:"lastHeartbeat"`
	RunningExecutions int              `json:"activeRuns" doc:"in-flight runs currently owned by this connection"`
	Capabilities      *CapabilitiesDTO `json:"capabilities,omitempty" doc:"execution backends this daemon advertised"`
}

func toRunnerConnectionDTO(c domain.RunnerConnection) RunnerConnectionDTO {
	return RunnerConnectionDTO{
		ID:                c.ID,
		RunnerID:          c.RunnerID,
		Fingerprint:       c.Fingerprint,
		AgentVersion:      c.AgentVersion,
		IP:                c.IP,
		ConcurrencyLimit:  c.ConcurrencyLimit,
		ConnectedAt:       c.ConnectedAt,
		DisconnectedAt:    c.DisconnectedAt,
		LastHeartbeat:     c.LastHeartbeat,
		RunningExecutions: c.RunningExecutions,
		Capabilities:      toCapabilitiesDTO(c.Capabilities),
	}
}

// ListRunnersInput selects one page of the org's runners, in id order.
type ListRunnersInput struct {
	OrgID string `path:"orgId"`
	pagecursor.Params
	Q      string `query:"q" maxLength:"200" doc:"substring of the runner id, any case"`
	Status string `query:"status" enum:"online,offline,disabled" doc:"online: enabled with a daemon connected; offline: enabled without one"`
}

// ListRunnersOutput returns one page of runners.
type ListRunnersOutput struct {
	Body struct {
		Runners []RunnerListItemDTO `json:"runners"`
		pagecursor.Page
	}
}

// CreateRunnerInput captures the orgId path param + JSON body.
type CreateRunnerInput struct {
	OrgID string `path:"orgId"`
	Body  struct {
		ID               string `json:"id"               minLength:"1" maxLength:"32" pattern:"^[A-Za-z0-9-]+$" doc:"Letters, digits and dashes."`
		ConcurrencyLimit *int   `json:"concurrencyLimit,omitempty" minimum:"0" doc:"0 = unlimited"`
		Enabled          *bool  `json:"enabled,omitempty"`
	}
}

// CreateRunnerOutput returns the new runner.
type CreateRunnerOutput struct {
	Body struct {
		Runner RunnerDTO `json:"runner"`
	}
}

// RunnerPathInput captures /orgs/{orgId}/runners/{runnerId}.
type RunnerPathInput struct {
	OrgID    string `path:"orgId"`
	RunnerID string `path:"runnerId"`
}

// GetRunnerOutput returns a single runner.
type GetRunnerOutput struct {
	Body struct {
		Runner RunnerDTO      `json:"runner"`
		Tasks  RunnerTasksDTO `json:"tasks"`
	}
}

// UpdateRunnerInput captures /orgs/{orgId}/runners/{runnerId} + JSON body.
type UpdateRunnerInput struct {
	OrgID    string `path:"orgId"`
	RunnerID string `path:"runnerId"`
	Body     struct {
		Enabled          *bool                      `json:"enabled,omitempty"`
		ConcurrencyLimit *int                       `json:"concurrencyLimit,omitempty" minimum:"0" doc:"0 = unlimited"`
		Clear            []string                   `json:"clear,omitempty" enum:"concurrencyLimit" doc:"optional fields to reset to unset (an omitted field is left unchanged); wins over a value sent for the same field"`
		Env              *map[string]string         `json:"env,omitempty" doc:"replaces the runner's variables; {} removes them all. Needs tasks.manage.edit on the runner too, since they reach its tasks' runs"`
		Secrets          map[string]*SecretInputDTO `json:"secrets,omitempty" doc:"patches the runner's secrets: a name left out keeps its value, null removes it. Needs tasks.manage.edit on the runner too, like env"`
	}
}

// UpdateRunnerOutput returns the updated runner.
type UpdateRunnerOutput struct {
	Body struct {
		Runner RunnerDTO `json:"runner"`
	}
}

// DeleteRunnerInput is identical to RunnerPathInput.
type DeleteRunnerInput = RunnerPathInput

// DeleteRunnerOutput is empty (204).
type DeleteRunnerOutput struct{}

// RestartRunnerInput is identical to RunnerPathInput.
type RestartRunnerInput = RunnerPathInput

// UpgradeRunnerInput names the runner and the daemon version to install.
type UpgradeRunnerInput struct {
	OrgID    string `path:"orgId"`
	RunnerID string `path:"runnerId"`
	Body     struct {
		Version string `json:"version" minLength:"1" maxLength:"64" doc:"The daemon version to install, e.g. 1.9.0."`
	}
}

// AgentCommandOutput is each connected daemon's answer to a restart or
// upgrade.
type AgentCommandOutput struct {
	Body DaemonResults
}

// DaemonResults is every connected daemon's answer to a command sent to a
// runner. delivered is true when at least one daemon accepted it; an empty
// results list means the runner was offline.
type DaemonResults struct {
	Delivered bool              `json:"delivered"`
	Reason    string            `json:"reason,omitempty" doc:"Why no daemon accepted the command, when the runner is online."`
	Results   []DaemonResultDTO `json:"results"`
}

// DaemonResultDTO is one daemon's answer. code is the daemon's error code
// (invalid, forbidden, busy, ...), "unsupported" when it can't do it, or
// "no_answer" when it didn't answer in time; empty when ok.
type DaemonResultDTO struct {
	ConnectionID string `json:"connectionId"`
	OK           bool   `json:"ok"`
	Code         string `json:"code,omitempty"`
	Message      string `json:"message,omitempty"`
}

// ListConnectionsInput selects one page of a runner's connection audit
// rows, newest first.
type ListConnectionsInput struct {
	RunnerPathInput
	pagecursor.Params
	Open bool `query:"open" doc:"only the connections still open"`
}

// ListConnectionsOutput returns one page of the audit rows.
type ListConnectionsOutput struct {
	Body struct {
		Connections []RunnerConnectionDTO `json:"connections"`
		pagecursor.Page
	}
}

// LiveConnectionDTO is one currently-open WS connection, read live from the
// live registry (never the DB). lastHeartbeat is the freshness anchor the
// dashboard renders as "Connected" / "last seen Xs ago".
type LiveConnectionDTO struct {
	RunnerID      string    `json:"runnerId"`
	ConnectionID  string    `json:"connectionId"`
	AgentVersion  *string   `json:"agentVersion,omitempty"`
	ConnectedAt   time.Time `json:"connectedAt"`
	LastHeartbeat time.Time `json:"lastHeartbeat"`
	// Restart is whether a restart from Station reaches this daemon, and why
	// not, so the dashboard can say so before the operator asks.
	Restart BackendCapabilityDTO `json:"restart"`
}

func toLiveConnectionDTO(c domain.RunnerConnection) LiveConnectionDTO {
	return LiveConnectionDTO{
		RunnerID:      c.RunnerID,
		ConnectionID:  c.ID,
		AgentVersion:  c.AgentVersion,
		ConnectedAt:   c.ConnectedAt,
		LastHeartbeat: c.LastHeartbeat,
		Restart:       connRestart(c),
	}
}

// connRestart is whether agent:restart reaches this daemon, and why not.
func connRestart(c domain.RunnerConnection) BackendCapabilityDTO {
	if ok, reason := c.Feature(domain.FeatureAgentRestart); !ok {
		return BackendCapabilityDTO{Reason: &reason}
	}
	return BackendCapabilityDTO{Available: true}
}

// ListLiveConnectionsOutput returns the live connections for a runner.
type ListLiveConnectionsOutput struct {
	Body struct {
		Connections []LiveConnectionDTO `json:"connections"`
	}
}

// SystemStatsDTO is one daemon's latest heartbeat-reported host snapshot.
// connectionId and fingerprint name the daemon (its live connection, and its
// identity across reconnects), host is its hostname and instanceName its
// `[daemon] name` label (empty when unset). The other fields reflect the
// instant the daemon built the heartbeat; reportedAt is when station recorded
// it, the freshness anchor for "as of Xs ago".
type SystemStatsDTO struct {
	ConnectionID string    `json:"connectionId"`
	Fingerprint  string    `json:"fingerprint"`
	InstanceName string    `json:"instanceName"`
	CPUUsage     float64   `json:"cpuUsage"`
	MemUsage     float64   `json:"memUsage"`
	MemTotal     int64     `json:"memTotal"`
	MemUsed      int64     `json:"memUsed"`
	CPUCores     int       `json:"cpuCores"`
	Uptime       string    `json:"uptime"`
	Version      string    `json:"version"`
	Host         string    `json:"host"`
	OS           string    `json:"os"`
	Arch         string    `json:"arch"`
	ReportedAt   time.Time `json:"reportedAt"`
}

func toSystemStatsDTO(s domain.SystemStats) SystemStatsDTO {
	return SystemStatsDTO{
		ConnectionID: s.ConnectionID,
		Fingerprint:  s.Fingerprint,
		InstanceName: s.InstanceName,
		CPUUsage:     s.CPUUsage,
		MemUsage:     s.MemUsage,
		MemTotal:     s.MemTotal,
		MemUsed:      s.MemUsed,
		CPUCores:     s.CPUCores,
		Uptime:       s.Uptime,
		Version:      s.Version,
		Host:         s.Host,
		OS:           s.OS,
		Arch:         s.Arch,
		ReportedAt:   s.ReportedAt,
	}
}

// GetSystemStatsOutput returns the latest live system snapshot of each of the
// runner's connected daemons, newest connection first. An empty list means no
// snapshot is on hand: the runner is offline (snapshots go with their
// connection) or its daemons are too old to report stats. The dashboard
// renders "no metrics" in that case.
type GetSystemStatsOutput struct {
	Body struct {
		Daemons []SystemStatsDTO `json:"daemons"`
	}
}

// ListRunsInput is RunnerPathInput plus the run list's paging, filters and
// sort.
type ListRunsInput struct {
	OrgID    string `path:"orgId"`
	RunnerID string `path:"runnerId"`
	runshandlers.RunListParams
}

// ListRunsOutput is one page of the runner's runs.
type ListRunsOutput struct {
	Body runshandlers.RunListPage
}
