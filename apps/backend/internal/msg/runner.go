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

// RunnerEnvChangedEvent is fired by API when a runner's variables change.
type RunnerEnvChangedEvent struct {
	OrgID    string `json:"orgId"`
	RunnerID string `json:"runnerId"`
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
// opens ConnectionID, every execution it still owns and the station-declared
// services (by task ID) it holds.
type RunnerInventoryEvent struct {
	OrgID        string   `json:"orgId"`
	RunnerID     string   `json:"runnerId"`
	ConnectionID string   `json:"connectionId"`
	ExecutionIDs []string `json:"executionIds"`
	Services     []string `json:"services"`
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

// DaemonCommandTimeout is how long Hub waits for each daemon's result to a
// command the API asked for (restart, upgrade, service control).
const DaemonCommandTimeout = 20 * time.Second

// Hub-side DaemonResult codes, next to the daemon's own error codes.
const (
	// DaemonResultUnsupported: the daemon can't do it (too old, or the
	// feature is unavailable on its host); Message says why. Not sent. A
	// feature its local policy turned off is `forbidden` instead.
	DaemonResultUnsupported = "unsupported"
	// DaemonResultNoAnswer: sent, but no result came back in time (or the
	// connection closed first).
	DaemonResultNoAnswer = "no_answer"
)

// DaemonResult is one daemon's answer to a command the API asked Hub to send.
// Code is the daemon's error code (invalid, forbidden, busy, ...) or one of
// the DaemonResult* codes above; empty when OK.
type DaemonResult struct {
	ConnectionID string `json:"connectionId"`
	OK           bool   `json:"ok"`
	Code         string `json:"code,omitempty"`
	Message      string `json:"message,omitempty"`
}

// DaemonResultsReply answers a request Hub fans out to a runner's daemons:
// one result per connection it addressed, empty when none was connected. Hub
// answers once every daemon answered or DaemonCommandTimeout passed, so a
// requester waits a little longer than that.
type DaemonResultsReply struct {
	Results []DaemonResult `json:"results"`
}

// Disconnect reasons the API asks the hub to close a runner's sockets for.
const (
	DisconnectReasonTokenRevoked  = "token-revoked"
	DisconnectReasonRunnerDeleted = "runner-deleted"
	DisconnectReasonOrgDeleted    = "org-deleted"
)

// Disconnect reasons the hub stores on a closed connection that the API
// tells apart for an offline runner; the hub has others it reads as lost.
const (
	DisconnectReasonGoodbye      = "client-goodbye" // the daemon said goodbye
	DisconnectReasonClientClosed = "client-closed"  // the daemon closed the socket cleanly
	DisconnectReasonPingTimeout  = "ping-timeout"   // the daemon went silent
	DisconnectReasonTokenExpired = "token-expired"  // its token expired while connected
)

// RunnerDisconnectCmd is the payload of cmd.runner.disconnect.{org}.{runner}:
// close the runner's connections authenticated with TokenHash (every
// connection when empty). Reason becomes the disconnect reason.
type RunnerDisconnectCmd struct {
	OrgID     string `json:"orgId"`
	RunnerID  string `json:"runnerId"`
	TokenHash string `json:"tokenHash,omitempty"`
	Reason    string `json:"reason"`
}

// RunnerAuthRequest is Hub → API request-reply once the daemon sent
// auth:proof, before its hello is read. The API holds the token key, so it
// checks the proof and derives the session keys; the hub holds the rest of
// the handshake: the ML-KEM shared secret and the transcript hash.
type RunnerAuthRequest struct {
	OrgID      string `json:"orgId"`
	TokenHash  string `json:"tokenHash"`
	Shared     []byte `json:"shared"`
	Transcript []byte `json:"transcript"`
	Proof      []byte `json:"proof"`
	IP         string `json:"ip,omitempty"`
}

// RunnerAuthReply is the API → Hub answer; if Authorized=false the WS is
// rejected with Reason (a runnerauth Reason* value). ExpiresAt is
// informational. KeyD2S and KeyS2D are the session's channel keys
// (runnerpsk.Keys), set when authorized; never log them.
type RunnerAuthReply struct {
	Authorized bool      `json:"authorized"`
	Reason     string    `json:"reason,omitempty"`
	OrgID      string    `json:"orgId,omitempty"`
	RunnerID   string    `json:"runnerId,omitempty"`
	ExpiresAt  time.Time `json:"expiresAt,omitempty"`
	KeyD2S     []byte    `json:"keyD2S,omitempty"`
	KeyS2D     []byte    `json:"keyS2D,omitempty"`
}
