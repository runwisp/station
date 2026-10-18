package msg

import (
	"encoding/json"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
)

// RunnerConnectedEvent is fired by Hub on every successful WS auth.
// Scheduler's offlinebackoff consumer picks it up and wakes the org.
type RunnerConnectedEvent struct {
	OrgID            string    `json:"orgId"`
	RunnerID         string    `json:"runnerId"`
	ConnectionID     string    `json:"connectionId"`
	Fingerprint      string    `json:"fingerprint,omitempty"`
	AgentVersion     string    `json:"agentVersion,omitempty"`
	IP               string    `json:"ip,omitempty"`
	ConcurrencyLimit *int      `json:"concurrencyLimit,omitempty"`
	ConnectedAt      time.Time `json:"connectedAt"`
}

// RunnerDisconnectedEvent is fired by Hub when a daemon WS closes.
type RunnerDisconnectedEvent struct {
	OrgID          string    `json:"orgId"`
	RunnerID       string    `json:"runnerId"`
	ConnectionID   string    `json:"connectionId"`
	DisconnectedAt time.Time `json:"disconnectedAt"`
	Reason         string    `json:"reason,omitempty"`
}

// RunnerTokenUsedEvent is fired by API when a runner token authenticates a
// daemon's WS upgrade (TopicRunnerTokenUsed).
type RunnerTokenUsedEvent struct {
	OrgID     string    `json:"orgId"`
	RunnerID  string    `json:"runnerId"`
	TokenHash string    `json:"tokenHash"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// RunnerInventoryEvent is fired by Hub when a daemon lists, in the hello that
// opens ConnectionID, every execution it still owns.
type RunnerInventoryEvent struct {
	OrgID        string   `json:"orgId"`
	RunnerID     string   `json:"runnerId"`
	ConnectionID string   `json:"connectionId"`
	ExecutionIDs []string `json:"executionIds"`
}

// NewRunnerConnectedEvent builds the connected event from a live connection,
// flattening the optional pointer fields to empty strings for the wire.
func NewRunnerConnectedEvent(conn domain.RunnerConnection) RunnerConnectedEvent {
	return RunnerConnectedEvent{
		OrgID:            conn.OrgID,
		RunnerID:         conn.RunnerID,
		ConnectionID:     conn.ID,
		Fingerprint:      strOrEmpty(conn.Fingerprint),
		AgentVersion:     strOrEmpty(conn.AgentVersion),
		IP:               strOrEmpty(conn.IP),
		ConcurrencyLimit: conn.ConcurrencyLimit,
		ConnectedAt:      conn.ConnectedAt,
	}
}

// EncodeCapabilities marshals a runner's capabilities to a JSON string for the
// audit row and the live connection record. Nil capabilities encode as a nil pointer (SQL NULL).
func EncodeCapabilities(caps *domain.RunnerCapabilities) (*string, error) {
	if caps == nil {
		return nil, nil
	}
	b, err := json.Marshal(caps)
	if err != nil {
		return nil, err
	}
	s := string(b)
	return &s, nil
}

func strOrEmpty(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// Agent actions a RunnerAgentRequest asks for.
const (
	RunnerAgentRestart = "restart"
	RunnerAgentUpgrade = "upgrade"
)

// RunnerAgentRequest is API -> Hub request-reply (TopicReqRunnerAgent): send
// agent:restart, or agent:upgrade to Version, to every daemon of the runner.
// The reply is a DaemonResultsReply with one result per live connection.
type RunnerAgentRequest struct {
	OrgID    string `json:"orgId"`
	RunnerID string `json:"runnerId"`
	Action   string `json:"action"`
	Version  string `json:"version,omitempty"`
}

