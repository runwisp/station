package wsserver

import (
	"encoding/json"
	"errors"
	"maps"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/protocol/daemon"
)

// InboundFrame is one daemon frame the transport hands to the hub's
// forwarder. Data is the envelope's payload; ID is set when the frame is a
// command, which the handler must answer with exactly one Reply.
type InboundFrame struct {
	ConnectionID string
	// Fingerprint is the sending daemon's (empty if it reported none).
	Fingerprint string
	OrgID       string
	RunnerID    string
	Type        string
	ID          string
	Data        json.RawMessage
}

// InboundHandler gets every daemon frame the transport doesn't handle itself
// (session frames, results, stream frames and service:status stay inside).
// It returns ErrUnhandled for a type it doesn't know, so an unknown command
// is answered `unsupported`. For execution:update any other error means the
// update was not handed off durably: the session is closed so the daemon
// resends it, and nothing past it is acknowledged.
type InboundHandler func(InboundFrame) error

// ErrUnhandled is what an InboundHandler returns for a type it doesn't know.
var ErrUnhandled = errors.New("wsserver: frame type not handled")

// WSConn is one live WebSocket. Public fields satisfy domain.RunnerConnection
// when projected via snapshot.
type WSConn struct {
	ID       string
	OrgID    string
	RunnerID string
	// Fingerprint is the daemon's install id (hello.installId).
	Fingerprint *string
	IP          *string
	ConnectedAt time.Time

	// origin is the scheme://host this daemon dialled to reach the station,
	// recorded at upgrade. It is the one address the daemon is known to reach
	// us on, so path-only upload URLs bound for it are completed with it.
	origin string
	// tokenHash is the runner token this socket authenticated with, so
	// revoking that token can close exactly the sockets that used it.
	tokenHash string
	// tokenExpires is when that token expires (zero: never); the watchdog
	// closes the socket then, since the token was only checked at upgrade.
	tokenExpires time.Time
	// hello is the raw hello payload until it has been forwarded.
	hello json.RawMessage

	ws *websocket.Conn
	// ch encrypts every frame; all writes go through it, the socket is only
	// closed directly.
	ch   *channel
	send chan []byte

	// mu guards the identity the daemon reports (hello, then agent:update)
	// and the command table.
	mu       sync.Mutex
	agent    daemon.AgentInfo
	features map[string]*daemon.FeatureStatus
	// pending holds the commands awaiting a result, by id; nil once the
	// connection has closed.
	pending map[string]*pending

	lastReceivedMs   atomic.Int64
	disconnectReason atomic.Value // stores string; first writer wins
	// lastHeartbeatWriteMs is when the registry heartbeat was last written
	// (0 = never); heartbeat skips writes closer together than
	// heartbeatWriteInterval.
	lastHeartbeatWriteMs atomic.Int64

	// Execution-update acknowledgement (ack.go).
	acks      ackState
	ackSent   atomic.Int64
	ackBroken atomic.Bool
	ackKick   chan struct{}

	// serviceStates is the last service:status state seen per service key on
	// this socket, used only to detect transitions into `fatal` / `degraded`.
	// Touched solely from the read loop, so no lock; it dies with the socket.
	serviceStates map[string]string
	// startupAlerts holds, per service key, the service:status payload of a
	// degraded alert raised during the startup grace (see
	// serviceStartupGrace). Read-loop only, like serviceStates.
	startupAlerts map[string][]byte
	// lastAlert, alertWindow and alerts rate-limit the service alerts this
	// socket raises (alertAllowed). Read-loop only.
	lastAlert   map[string]time.Time
	alertWindow time.Time
	alerts      int
	// alerted holds the services with an alert forwarded and no all-clear
	// yet (forwardAlert). Read-loop only.
	alerted map[string]bool

	// windowStart and windowFrames count the frames read in the current
	// second, for throttle. Read-loop only.
	windowStart  time.Time
	windowFrames int
}

// identify records what the daemon says about itself. nil arguments leave
// the current value (agent:update sends only what changed).
// maxIdentityBytes bounds what a connection keeps of its daemon's identity
// (agent info, features, labels), and maxInstallIDLen its install id: both
// are held for the connection's life and copied into its live record, so a
// few MB per socket over many sockets would add up.
const (
	maxIdentityBytes = 16 << 10
	maxInstallIDLen  = 128
)

// identitySize approximates the bytes identify would keep; each map entry
// costs a little on top of its strings, so a million empty labels count too.
func identitySize(agent *daemon.AgentInfo, features map[string]*daemon.FeatureStatus) int {
	const entry = 16
	n := 0
	if agent != nil {
		n += len(agent.Version) + len(agent.Os) + len(agent.Arch) + len(agent.Host) + len(agent.Name)
	}
	for k, f := range features {
		n += entry + len(k)
		if f != nil {
			n += len(f.Reason)
		}
	}
	return n
}

func (w *WSConn) identify(agent *daemon.AgentInfo, features map[string]*daemon.FeatureStatus) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if agent != nil {
		w.agent = *agent
	}
	if features != nil {
		w.features = maps.Clone(features)
	}
}

// agentInfo returns the daemon's identity as last reported.
func (w *WSConn) agentInfo() daemon.AgentInfo {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.agent
}

// feature reports whether the daemon can use the optional feature now, and
// why not.
func (w *WSConn) feature(name string) (bool, string) {
	return w.snapshot().Feature(name)
}

// featureRefusal is the code a command needing a feature the daemon can't
// use is refused with: forbidden when it reports the feature disabled.
func (w *WSConn) featureRefusal(name string) daemon.ErrorCode {
	w.mu.Lock()
	defer w.mu.Unlock()
	if f := w.features[name]; f != nil && f.State == daemon.FeatureStateDisabled {
		return daemon.ErrorCodeForbidden
	}
	return daemon.ErrorCodeUnsupported
}

func (w *WSConn) snapshot() domain.RunnerConnection {
	w.mu.Lock()
	defer w.mu.Unlock()
	features := make(map[string]domain.BackendCapability, len(w.features))
	for name, f := range w.features {
		if f == nil {
			continue
		}
		capability := domain.BackendCapability{Available: f.State == daemon.FeatureStateAvailable}
		if f.Reason != "" {
			reason := f.Reason
			capability.Reason = &reason
		}
		features[name] = capability
	}
	exec := func(kind string) domain.BackendCapability { return features[domain.FeatureExecPrefix+kind] }
	conn := domain.RunnerConnection{
		ID:           w.ID,
		OrgID:        w.OrgID,
		RunnerID:     w.RunnerID,
		Fingerprint:  w.Fingerprint,
		AgentVersion: nilIfBlank(w.agent.Version),
		IP:           w.IP,
		Capabilities: &domain.RunnerCapabilities{
			Shell: exec("shell"), Container: exec("container"), HTTP: exec("http"), Config: exec("config"),
		},
		Features:      features,
		ConnectedAt:   w.ConnectedAt,
		LastHeartbeat: w.ConnectedAt,
	}
	if compose, ok := features[domain.FeatureExecPrefix+"compose"]; ok {
		conn.Capabilities.Compose = &compose
	}
	// Unlike compose, absent means unavailable: a daemon that predates it.
	secrets := features[domain.FeatureExecPrefix+"secrets"]
	conn.Capabilities.Secrets = &secrets
	return conn
}

func (w *WSConn) setReason(reason string) { w.disconnectReason.CompareAndSwap(nil, reason) }

func (w *WSConn) reason() string {
	if v := w.disconnectReason.Load(); v != nil {
		return v.(string)
	}
	return "unknown"
}

// Sender is the subset of *Server the hub's forwarder and router depend on.
// Declared here, next to its sole implementation, so both share one
// contract.
type Sender interface {
	// Command sends a command and calls c.OnResult with its result.
	Command(connectionID string, c Command) (string, error)
	// Send sends a frame that is not a command (no result).
	Send(connectionID, typ string, data any) error
	// Reply answers the daemon's command replyTo with its result data, or
	// with failure.
	Reply(connectionID, replyTo string, data any, failure *daemon.ErrorInfo) error
	// RunnerConns returns every live connection of the runner, newest first.
	RunnerConns(orgID, runnerID string) []string
	// FingerprintConn returns the runner's newest live connection from the
	// daemon install with this fingerprint (one that reconnected keeps it).
	FingerprintConn(orgID, runnerID, fingerprint string) (string, bool)
	// AbsoluteURL completes a path-only URL against the origin the connection
	// dialled; absolute URLs come back unchanged.
	AbsoluteURL(connectionID, u string) string
}

// AbsoluteURL returns u made absolute against the origin connectionID's daemon
// dialled at upgrade. The signed upload URLs the station issues are path-only
// unless RUNWISP_STORAGE_BASE_URL names a base: the station can't know its own
// public address, but the daemon just reached it on one, so that is where its
// upload goes. A URL that is already absolute passes through untouched, as
// does an empty one or one for a connection that has gone away.
func (s *Server) AbsoluteURL(connectionID, u string) string {
	if !strings.HasPrefix(u, "/") || strings.HasPrefix(u, "//") {
		return u
	}
	conn := s.lookup(connectionID)
	if conn == nil || conn.origin == "" {
		return u
	}
	return conn.origin + u
}

// Send enqueues a frame of type typ carrying data on the connection. A
// cancel bounds the wait for its command's result (armCancel).
func (s *Server) Send(connectionID, typ string, data any) error {
	frame, err := encodeFrame(daemon.Envelope{Type: typ}, data)
	if err != nil {
		return err
	}
	if c, ok := data.(daemon.Cancel); ok {
		s.armCancel(connectionID, c.Command)
	}
	return s.enqueue(connectionID, frame)
}

// Reply enqueues the result answering the daemon's command replyTo: data is
// the command's own result (nil for none), or failure says why it failed.
// Every command gets exactly one result, so with no room for it the
// connection is closed: the daemon reconnects and asks again.
func (s *Server) Reply(connectionID, replyTo string, data any, failure *daemon.ErrorInfo) error {
	if failure != nil {
		data = nil
	}
	frame, err := encodeFrame(daemon.Envelope{Type: daemon.TypeResult, ReplyTo: replyTo, Error: failure}, data)
	if err != nil {
		return err
	}
	err = s.enqueue(connectionID, frame)
	if conn := s.lookup(connectionID); conn != nil && errors.Is(err, ErrSendBufferFull) {
		go s.closeWith(conn, overloaded("the station couldn't answer a command; send it again"), "reply-dropped")
	}
	return err
}

// enqueue puts frame on the connection's send channel. It fails when the
// connection is gone or its buffer is full (the caller retries later).
func (s *Server) enqueue(connectionID string, frame []byte) error {
	conn := s.lookup(connectionID)
	if conn == nil {
		return ErrUnknownConnection
	}
	select {
	case conn.send <- frame:
		return nil
	default:
		return ErrSendBufferFull
	}
}

// ErrUnknownConnection is returned when the connection is unknown (or has
// gone away).
var ErrUnknownConnection = errors.New("wsserver: unknown connection")

// ErrSendBufferFull is returned when the per-conn outbound buffer is
// saturated.
var ErrSendBufferFull = errors.New("wsserver: send buffer full")
