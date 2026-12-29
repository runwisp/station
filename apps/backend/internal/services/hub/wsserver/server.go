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
	"cmp"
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
	"github.com/runwisp/station-backend/internal/msg"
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
	// UsageReports: the daemon sends usage:report.
	UsageReports bool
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
	// Dropped reports a runner token revoked or deleted lately. Sockets on
	// one close at their next ping: the disconnect command travels as a
	// best-effort message and may be lost. nil: none are.
	Dropped func(tokenHash string) bool
}

// Server upgrades incoming HTTP and runs the per-connection loops.
type Server struct {
	clientIP           func(*http.Request) string
	origin             func(*http.Request) string
	dropped            func(tokenHash string) bool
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
	// revoked: token hash or org id -> when CloseRunner/CloseOrg
	// closed it. add refuses a matching connection for revokedFor, so a
	// handshake that authenticated before the revoke and sends its hello
	// after it doesn't slip in (see add).
	revoked map[string]time.Time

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
	logger := cmp.Or(cfg.Logger, slog.Default())
	clock := cmp.Or(cfg.Clock, timex.System())
	session := cfg.Session
	session.HeartbeatInterval = orDefault(session.HeartbeatInterval, DefaultHeartbeatInterval)
	session.HeartbeatTimeout = orDefault(session.HeartbeatTimeout, DefaultHeartbeatTimeout)
	session.MaxFrameBytes = orDefault(session.MaxFrameBytes, DefaultMaxFrameBytes)
	session.StatsInterval = max(session.StatsInterval, 0)
	clientIP := cfg.ClientIP
	if clientIP == nil {
		clientIP = httpx.ClientIPResolver(nil, nil)
	}
	origin := cfg.Origin
	if origin == nil {
		origin = func(r *http.Request) string { return httpx.RequestOrigin(nil, r) }
	}
	return &Server{
		clientIP:           clientIP,
		origin:             origin,
		dropped:            cfg.Dropped,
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
		revoked:        make(map[string]time.Time),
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
		// No Origin check: a daemon authenticates by proving it holds the
		// runner token's key (channel.go), which a cross-site page doesn't
		// have, so it can't open an authenticated socket.
		InsecureSkipVerify: true,
		// Encrypted frames don't compress. ponytail: log batches travel about
		// 5x larger than with permessage-deflate; compress before sealing if
		// that bandwidth matters.
		CompressionMode: websocket.CompressionDisabled,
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

	// Into the hub's maps before Register announces the connection: the
	// scheduler dispatches to it by ID as soon as the registry lists it. A
	// frame queued before the write loop starts goes out after welcome.
	// remove is deferred first, so it runs after Unregister (LIFO).
	if !s.add(conn) {
		gb := limitReached("this runner or its organization has too many live connections")
		if s.isRevoked(conn) {
			gb = revoked("this runner token was revoked or its runner deleted")
		}
		s.refuse(ctx, c, conn.ch, gb)
		return
	}
	defer s.remove(conn)

	if err := s.registry.Register(ctx, conn.snapshot()); err != nil {
		s.logger.Warn("registry register", "err", err)
		s.refuse(ctx, c, conn.ch, overloaded("the station couldn't register the connection"))
		return
	}
	defer func() {
		reason := conn.reason()
		conn.failPending()
		s.registry.Unregister(context.Background(), conn.OrgID, conn.RunnerID, conn.ID, reason)
		// A clean close (the hub draining, the daemon leaving) logs at Info;
		// Warn is for disconnects that might signal a fault.
		logClosed := s.logger.Warn
		switch reason {
		case "server-shutdown", msg.DisconnectReasonClientClosed, msg.DisconnectReasonGoodbye, "duplicate-install":
			logClosed = s.logger.Info
		}
		logClosed("wsserver: connection closed",
			"orgId", conn.OrgID, "runnerId", conn.RunnerID, "connId", conn.ID, "reason", reason)
	}()

	// The hello's inventory goes out before welcome, so the scheduler sees
	// what the daemon still owns before anything it resends after welcome.
	s.forward(conn, InboundFrame{Type: typeHello, Data: conn.hello})
	conn.hello = nil

	if err := writeSealed(ctx, conn.ch, s.welcome(conn, tasksKnown)); err != nil {
		conn.setReason("send-welcome")
		_ = c.CloseNow()
		return
	}
	s.logger.Info("wsserver: connection registered",
		"orgId", conn.OrgID, "runnerId", conn.RunnerID, "connId", conn.ID)

	// Shutdown sets closed before snapshotting the connections map, so
	// either the snapshot saw this conn (and closes it) or this check fires.
	// Both may: this check then says goodbye too, since a bare close racing
	// ahead of Shutdown's goodbye would leave the daemon without its
	// reconnect delay. A daemon acts on the first goodbye it reads.
	if s.closed.Load() {
		s.closeWith(conn, draining(), "server-shutdown")
	}

	conn.lastReceivedMs.Store(s.clock.Now().UnixMilli())

	// Run the loops; the first to finish cancels the others.
	g, loopCtx := errgroup.WithContext(ctx)
	g.Go(func() error { s.readLoop(loopCtx, conn); return errStop })
	g.Go(func() error { s.writeLoop(loopCtx, conn); return errStop })
	g.Go(func() error { s.watchdog(loopCtx, conn); return errStop })
	g.Go(func() error { s.ackLoop(loopCtx, conn); return errStop })
	_ = g.Wait()
	_ = c.Close(websocket.StatusNormalClosure, "")
}

// Shutdown tells every daemon to reconnect shortly (goodbye draining),
// closes its socket, and waits (bounded by ctx) for the per-connection
// handlers to finish, including their deferred Unregister, which stamps
// disconnected_at on the runner_connections audit row. websocket.Accept
// hijacks the conn, so http.Server.Shutdown neither closes nor waits for
// these handlers.
func (s *Server) Shutdown(ctx context.Context) {
	s.closed.Store(true)

	s.mu.RLock()
	conns := make([]*WSConn, 0, len(s.connections))
	for _, conn := range s.connections {
		conns = append(conns, conn)
	}
	s.mu.RUnlock()

	// Each goodbye write is bounded by goodbyeWriteTimeout, so a slow peer
	// can't hold the drain up.
	var wg sync.WaitGroup
	for _, conn := range conns {
		wg.Go(func() { s.closeWith(conn, draining(), "server-shutdown") })
	}
	wg.Wait()

	done := make(chan struct{})
	go func() {
		s.handlers.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
		s.logger.Warn("wsserver: shutdown timed out waiting for handlers", "open", len(conns))
	}
}
