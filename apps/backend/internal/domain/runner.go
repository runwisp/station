package domain

import (
	"cmp"
	"strings"
	"time"
)

// Runner mirrors the per-org `runners` row.
type Runner struct {
	ID      string
	Enabled bool
	// ConcurrencyLimit is the runner's shared ceiling. What a task does when
	// it is full is the task's ConcurrencyBehavior: a runner is shared by many
	// tasks, so that is a per-task policy. (The runners table still has a
	// concurrency_behavior column; nothing reads it.)
	ConcurrencyLimit *int
	TaskNames        []string
	UpdatedAt        time.Time
	// StationDispatch is whether the runner's daemon runs Station-authored
	// scripts (RUNWISP_ALLOW=station-dispatch), as advertised by its newest
	// connection. Nil until the runner has connected.
	StationDispatch *bool
	// Capabilities is what the newest connection advertised; nil until the
	// runner has connected.
	Capabilities *RunnerCapabilities
	// LastSeenAt is when the newest connection closed (opened, while it is
	// open); nil until the runner has connected.
	LastSeenAt *time.Time
	// TokenExpiresAt is when the runner's first still-valid token expires;
	// nil without one. Not a column: runnermgmt fills it on reads.
	TokenExpiresAt *time.Time
	// TaskCount is how many live tasks target the runner, QueuedCount how many
	// of its runs wait to be sent. Not columns: set by the runner list only.
	TaskCount   int
	QueuedCount int
}

// Runner list statuses: as the dashboard shows them, a disabled runner is
// disabled whatever its connections, an enabled one online while a daemon
// holds a live connection.
const (
	RunnerStatusOnline   = "online"
	RunnerStatusOffline  = "offline"
	RunnerStatusDisabled = "disabled"
)

// RunnerPageKey is where a newest-first page of a runner's tokens or
// connections ends: the last row's time (created, connected) and its id (a
// token's hash).
type RunnerPageKey struct {
	At time.Time
	ID string
}

// RunnerListFilter selects one page of the runner list, in id order.
type RunnerListFilter struct {
	// Q is a substring of the id, any case; Status one of RunnerStatus*.
	Q, Status string
	// Online lists the org's runners with a live connection; the status
	// filter needs it.
	Online []string
	// After is the last id of the previous page; "" for the first.
	After string
	Limit int
}

// RunnerTaskCounts sums up a runner's live (not trashed) tasks: all of them,
// the disabled ones, and the ones whose newest run failed. RunningServices,
// its services with an instance up, comes from the live registry.
type RunnerTaskCounts struct {
	Total, Disabled, Failing, RunningServices int
}

// BackendCapability is one entry in RunnerCapabilities, and the status of one
// optional daemon feature: whether it can be used now, and why not.
type BackendCapability struct {
	Available bool
	Reason    *string
}

// RunnerCapabilities is the set of execution backends a connection advertised
// in its handshake (its exec.* features).
type RunnerCapabilities struct {
	Shell     BackendCapability
	Container BackendCapability
	HTTP      BackendCapability
	Config    BackendCapability
	// Compose is nil in capabilities stored before it was recorded: unknown,
	// not unavailable.
	Compose *BackendCapability
}

// Optional daemon features a station acts on (hello.features in the daemon
// protocol). Everything else in the protocol is baseline. A spec type X needs
// "exec." + X.
const (
	FeatureExecPrefix   = "exec."
	FeatureAgentRestart = "agent.restart"
	FeatureAgentUpgrade = "agent.upgrade"
)

// RunnerConnection mirrors the per-org `runner_connections` audit row plus
// the live registry record. `DisconnectedAt` is nil while the connection is open.
//
// OrgID is a live-only field: it is not persisted in runner_connections
// (per-org DBs make org_id implicit), but Hub needs it on Register so the
// registry key + audit-DB open can be derived without re-parsing the
// daemon's bearer token.
type RunnerConnection struct {
	ID       string
	OrgID    string
	RunnerID string
	// Fingerprint is the daemon's install id (hello.instanceId): stable across
	// its reconnects and restarts, shared by no other daemon.
	Fingerprint      *string
	AgentVersion     *string
	IP               *string
	Capabilities     *RunnerCapabilities
	ConcurrencyLimit *int
	// Features is every optional feature the daemon understands, by name,
	// with whether it can be used now (see Feature). A name it doesn't
	// understand is absent.
	Features          map[string]BackendCapability
	ConnectedAt       time.Time
	DisconnectedAt    *time.Time
	LastHeartbeat     time.Time
	RunningExecutions int
}

