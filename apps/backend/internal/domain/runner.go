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
	// Env is the runner's variables, managed in Station: merged under the env
	// of each task whose env Station supplies (see Task.DaemonKnobs).
	Env map[string]string
	// Secrets are the runner's write-only variables: name to sealed value,
	// merged like Env (disjoint from it) and redacted from run output.
	Secrets   map[string]string
	UpdatedAt time.Time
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
	// LastCloseReason is the hub's reason the newest connection closed
	// (client-goodbye, ping-timeout, token-expired...); '' while it is open
	// or when unknown. Read by GetRunnerByID only.
	LastCloseReason string
	// ExpiredTokenAt is when a daemon last tried to connect as the runner
	// with an expired token, if after LastSeenAt. Not a column: runnermgmt
	// fills it from memory on reads.
	ExpiredTokenAt *time.Time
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
// the disabled ones, and the ones whose newest run failed; Queued, its runs
// waiting to be sent. RunningServices, its services with an instance up,
// comes from the live registry.
type RunnerTaskCounts struct {
	Total, Disabled, Failing, RunningServices, Queued int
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
	// Secrets is whether the daemon takes secrets (exec.secrets); nil in
	// capabilities stored before it was recorded.
	Secrets *BackendCapability
}

// Backend is what the runner's newest connection said of the backend that
// runs spec type typ; nil when it said nothing (it never connected, or its
// daemon predates the type), so the runner may still run it.
func (r Runner) Backend(typ string) *BackendCapability {
	c := r.Capabilities
	if c == nil {
		return nil
	}
	switch typ {
	case "shell":
		return &c.Shell
	case "container":
		return &c.Container
	case "http":
		return &c.HTTP
	case "config":
		return &c.Config
	case "compose":
		return c.Compose
	}
	return nil
}

// Optional daemon features a station acts on (hello.features in the daemon
// protocol). Everything else in the protocol is baseline. A spec type X needs
// "exec." + X.
const (
	FeatureExecPrefix   = "exec."
	FeatureAgentRestart = "agent.restart"
	FeatureAgentUpgrade = "agent.upgrade"
	// FeatureUsageSeries: the daemon has the CPU and memory history of its runs.
	FeatureUsageSeries = "usage.series"
	// FeatureUsageReport: it reports the history of its machine.
	FeatureUsageReport = "usage.report"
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
	// Fingerprint is the daemon's install id (hello.installId): stable across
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

// Feature reports whether the connection's daemon can use the optional
// feature name now, and why not when it can't.
func (c RunnerConnection) Feature(name string) (bool, string) {
	f, ok := c.Features[name]
	switch {
	case !ok:
		return false, "this daemon version doesn't support it; upgrade runwisp on its host"
	case f.Available:
		return true, ""
	case f.Reason != nil && *f.Reason != "":
		return false, *f.Reason
	}
	return false, "the daemon says it is unavailable"
}

// NewestConnectionFirst orders a runner's connections newest first: the later
// ConnectedAt, then the larger ID (connection IDs are ULIDs, which sort by
// creation time). The hub routes a runner-addressed command to the first
// connection in this order and the scheduler dispatches to it, so both sort
// with this one function.
func NewestConnectionFirst(aAt time.Time, aID string, bAt time.Time, bID string) int {
	return cmp.Or(bAt.Compare(aAt), strings.Compare(bID, aID))
}

// SystemStats is the latest live host snapshot a daemon reports
// (agent:stats), with its identity from the handshake. Station keeps only each connection's most-recent snapshot in the
// live registry (never the org DB, per the no-per-heartbeat-write cost rule);
// a runner with several daemons has one per connection. ConnectionID names the
// connection it came from and Fingerprint (filled in on read) that daemon.
// Host is the daemon's hostname, InstanceName its `[daemon] name` label (empty
// when unset). ReportedAt is stamped station-side when the snapshot is
// written, so the reader can tell how fresh it is independent of the daemon's
// clock.
type SystemStats struct {
	ConnectionID string
	Fingerprint  string
	InstanceName string
	CPUUsage     float64
	MemUsage     float64
	MemTotal     int64
	MemUsed      int64
	CPUCores     int
	Uptime       string
	Version      string
	Host         string
	OS           string
	Arch         string
	ReportedAt   time.Time
}

// RunnerToken mirrors the per-org `runner_tokens` row. Only the hash is
// stored, never the plaintext.
type RunnerToken struct {
	Hash       string
	RunnerID   string
	Hint       string
	CreatedAt  time.Time
	LastUsedAt *time.Time
	ExpiresAt  time.Time
	// CreatedBy is the user who minted it.
	CreatedBy string
	// SealedKey is the token key the daemon handshake authenticates with
	// (runnerpsk.TokenKey), sealed at rest.
	SealedKey string
}

// Token format constants: rwrun_ and the base62 of org * 2^256 + secret, the
// org packed as base-38 digits (orgtoken.New). The daemon reads the org id
// from the token, so the format is part of the protocol (the daemon repo's
// AsyncAPI spec, Authentication).
const (
	RunnerTokenPrefix = "rwrun_"
	// RunnerTokenSecretBytes is 32 so the token key keeps 128 bits against
	// a quantum search (Grover halves it).
	RunnerTokenSecretBytes = 32
)
