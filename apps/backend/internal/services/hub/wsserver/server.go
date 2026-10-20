// Package wsserver implements the daemon-facing WebSocket transport (protocol
// v1, subprotocol runwisp.v1). It owns the handshake (hello, authentication
// through the API by request-reply, welcome or goodbye), the hub's
// connections map, the per-connection command table that pairs every command
// with its result, execution-update acknowledgements, and the read, write and
// liveness loops.
//
// Hard rule: only packages under internal/services/hub import
// github.com/coder/websocket (depguard fence).
package wsserver

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"runtime/pprof"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/semaphore"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/platform/httpx"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/metrics"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

// Defaults if Config fields are zero.
const (
	DefaultAuthRequestTimeout = 5 * time.Second
	DefaultWatchdogInterval   = 2 * time.Second
	DefaultHelloTimeout       = 10 * time.Second
	DefaultCommandTimeout     = 30 * time.Second
	DefaultAckDelay           = time.Second
	DefaultSendBufferSize     = 64
	DefaultWriteTimeout       = 5 * time.Second

	DefaultHeartbeatInterval = 15 * time.Second
	DefaultHeartbeatTimeout  = 45 * time.Second
	DefaultMaxFrameBytes     = 4 << 20
)

// goodbyeWriteTimeout bounds the goodbye written to a connection the hub is
// closing; a peer too slow to take it just gets the close.
const goodbyeWriteTimeout = time.Second

// errStop is returned by each of the connection's errgroup goroutines so
// errgroup.WithContext cancels the others as soon as any one returns.
var errStop = errors.New("wsserver: loop stopped")

// Session is the session parameters every welcome hands a daemon.
type Session struct {
	// HeartbeatInterval is how often the daemon pings; HeartbeatTimeout how
	// long either side waits on a silent peer before closing.
	HeartbeatInterval time.Duration
	HeartbeatTimeout  time.Duration
	// StatsInterval is how often the daemon sends agent:stats; 0 = never.
	StatsInterval time.Duration
	// MaxFrameBytes is the largest frame the hub reads.
	MaxFrameBytes int
}

// Config groups Server constructor arguments.
type Config struct {
	// AuthRequester carries the handshake's two API questions: is this
	// runner token valid, and is this task catalog already known.
	AuthRequester      core.Requester
	Registry           *memstate.ConnectionRegistry
	Logger             *slog.Logger
	Clock              timex.Clock
	AuthRequestTimeout time.Duration
	WatchdogInterval   time.Duration
	HelloTimeout       time.Duration
	// CommandTimeout bounds the wait for a command's result unless the
	// command sets its own.
	CommandTimeout time.Duration
	// AckDelay batches execution-update acks: at most one per AckDelay.
	AckDelay       time.Duration
	Session        Session
	SendBufferSize int
	// ReadBudgetWait is how long a frame waits for the read budget (see
	// DefaultReadBudgetWait); tests shorten it.
	ReadBudgetWait time.Duration
	Metrics        *metrics.Registry
	// ClientIP resolves the daemon's address for the auth request and the
	// connection audit row, honouring the trusted-proxy list. nil: the peer.
	ClientIP func(*http.Request) string
	// Origin resolves the scheme://host the daemon dialled, honouring the
	// trusted-proxy list; path-only upload URLs sent to the daemon are made
	// absolute against it (see AbsoluteURL). nil: the request's own Host.
	Origin func(*http.Request) string
}

// Server upgrades incoming HTTP and runs the per-connection loops.
type Server struct {
	clientIP           func(*http.Request) string
	origin             func(*http.Request) string
	requester          core.Requester
	registry           *memstate.ConnectionRegistry
	logger             *slog.Logger
	clock              timex.Clock
	authRequestTimeout time.Duration
	watchdogInterval   time.Duration
	helloTimeout       time.Duration
	commandTimeout     time.Duration
	ackDelay           time.Duration
	session            Session
	sendBufferSize     int
	metrics            *metrics.Registry
	// readBudget is the station-wide read budget (see readbudget.go).
	readBudget     *semaphore.Weighted
	readBudgetWait time.Duration
	inbound        atomic.Pointer[InboundHandler]

	mu          sync.RWMutex
	connections map[string]*WSConn            // connectionID -> conn
	byRunner    map[string]map[string]*WSConn // {orgID:runnerID} -> connectionID -> conn
	unapplied   map[string]int                // orgID -> updates queued, not applied yet
	orgConns    map[string]int                // orgID -> live connections

	// closed flips on Shutdown; serveHTTP rejects new upgrades after it.
	closed atomic.Bool
	// handlers tracks registered connections so Shutdown can wait for each
	// handler's deferred Unregister (the audit-row disconnected_at stamp).
	// http.Server.Shutdown can't do this: websocket.Accept hijacks the
	// conn, so the std library neither closes nor waits for WS handlers.
	handlers sync.WaitGroup
}

// New builds a Server.
func New(cfg Config) *Server {
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	clock := cfg.Clock
	if clock == nil {
		clock = timex.System()
	}
	session := cfg.Session
	session.HeartbeatInterval = orDefault(session.HeartbeatInterval, DefaultHeartbeatInterval)
	session.HeartbeatTimeout = orDefault(session.HeartbeatTimeout, DefaultHeartbeatTimeout)
	session.MaxFrameBytes = orDefault(session.MaxFrameBytes, DefaultMaxFrameBytes)
	session.StatsInterval = max(session.StatsInterval, 0)
	clientIP := cfg.ClientIP
	if clientIP == nil {
		clientIP = peerIP
	}
	origin := cfg.Origin
	if origin == nil {
		origin = func(r *http.Request) string { return httpx.RequestOrigin(nil, r) }
	}
	return &Server{
		clientIP:           clientIP,
		origin:             origin,
		requester:          cfg.AuthRequester,
		registry:           cfg.Registry,
		logger:             logger,
		clock:              clock,
		authRequestTimeout: orDefault(cfg.AuthRequestTimeout, DefaultAuthRequestTimeout),
		watchdogInterval:   orDefault(cfg.WatchdogInterval, DefaultWatchdogInterval),
		helloTimeout:       orDefault(cfg.HelloTimeout, DefaultHelloTimeout),
		commandTimeout:     orDefault(cfg.CommandTimeout, DefaultCommandTimeout),
		ackDelay:           orDefault(cfg.AckDelay, DefaultAckDelay),
		session:            session,
		sendBufferSize:     orDefault(cfg.SendBufferSize, DefaultSendBufferSize),
		metrics:            cfg.Metrics,
		// Room for at least one largest frame, which could otherwise never
		// be read whole.
		readBudget:     semaphore.NewWeighted(max(DefaultReadBudget, int64(session.MaxFrameBytes)+readChunk)),
		readBudgetWait: orDefault(cfg.ReadBudgetWait, DefaultReadBudgetWait),
		connections:    make(map[string]*WSConn),
		byRunner:       make(map[string]map[string]*WSConn),
		unapplied:      make(map[string]int),
		orgConns:       make(map[string]int),
	}
}

func orDefault[T int | time.Duration](v, def T) T {
	if v <= 0 {
		return def
	}
	return v
}

// SetInboundHandler installs the callback that gets every daemon frame the
// transport doesn't handle itself (see InboundHandler).
func (s *Server) SetInboundHandler(h InboundHandler) {
	s.inbound.Store(&h)
}

// Handler returns the http.Handler that handles WS upgrades.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(s.serveHTTP)
}

func (s *Server) serveHTTP(w http.ResponseWriter, r *http.Request) {
	if s.closed.Load() {
		http.Error(w, "shutting down", http.StatusServiceUnavailable)
		return
	}
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		Subprotocols: []string{subprotocol},
		// No Origin check: daemons authenticate with the bearer runner token,
		// which a browser page can't attach to a WebSocket handshake, so a
		// cross-site page can't open an authenticated socket.
		InsecureSkipVerify: true,
		// permessage-deflate when the daemon offers it: log batches shrink
		// about 5x. No context takeover keeps no flate state per connection
		// (1.2 MB each otherwise); frames under 512 bytes go uncompressed.
		// The read limit counts decompressed bytes.
		CompressionMode: websocket.CompressionNoContextTakeover,
	})
	if err != nil {
		s.logger.Warn("ws accept", "err", err)
		return
	}
	// ctx detaches from the HTTP request because (per coder/websocket docs)
	// using r.Context() after Accept is unsafe.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	conn, tasksKnown, ok := s.handshake(ctx, c, r)
	if !ok {
		return
	}

	// The connection's work, and every goroutine it starts, runs under the
	// pprof label org=<orgId>, so a CPU profile can be split by org.
	ctx = pprof.WithLabels(ctx, pprof.Labels("org", conn.OrgID))
	pprof.SetGoroutineLabels(ctx)
	defer pprof.SetGoroutineLabels(context.Background())

	// Count the handler BEFORE Register: Shutdown waits on s.handlers to be
	// sure the deferred Unregister stamps the "connected" audit row Register
	// writes. Done runs after that Unregister (LIFO).
	s.handlers.Add(1)
	defer s.handlers.Done()

