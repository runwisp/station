package wsserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/coder/websocket"
	"github.com/oklog/ulid/v2"
	"golang.org/x/mod/semver"

	"github.com/runwisp/station-backend/internal/auth/runnerpsk"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/wire"
	"github.com/runwisp/station-backend/internal/protocol/daemon"
)

const subprotocol = daemon.Subprotocol

// maxHelloBytes caps the hello, whatever MaxFrameBytes is: the protocol
// promises a daemon 1 MiB for it (identity plus an inventory of at most 4096
// runs at ~60 bytes each).
const maxHelloBytes = 1 << 20

// typeHello is the InboundFrame type the hello is forwarded under once its
// connection is registered (for the inventory it carries).
const typeHello = daemon.TypeHello

// Retry delays the goodbyes ask for. A daemon adds jitter to each, and waits
// a random part of drainRetryAfter, so a fleet spreads out.
const (
	overloadedRetryAfter = 5_000
	drainRetryAfter      = 2_000
	longRetryAfter       = 300_000
)

// handshake authenticates the daemon, reads its hello and builds its
// connection. ok=false means the socket was refused (goodbye sent and
// closed). tasksKnown is welcome.tasksHashKnown.
func (s *Server) handshake(ctx context.Context, c *websocket.Conn, r *http.Request) (conn *WSConn, tasksKnown, ok bool) {
	if c.Subprotocol() != subprotocol {
		_ = c.Close(websocket.StatusPolicyViolation, "unsupported protocol")
		return nil, false, false
	}
	if r.Header.Get("Authorization") != "" {
		s.refuse(ctx, c, nil, bearerGoodbye())
		return nil, false, false
	}
	// Authentication comes before a byte of the hello is read. Reading
	// buffers the whole message, so an unauthenticated socket could
	// otherwise hold ~1 MiB of station memory for the hello timeout from a
	// never-finished frame, and enough of them take the station down. A
	// stranger now costs three frames of at most maxAuthFrameBytes, one
	// ML-KEM encapsulation and one auth check.
	auth, ok := s.authenticate(ctx, c, r)
	if !ok {
		return nil, false, false
	}
	ch := auth.ch
	// The hello still gets its own cap rather than the session frames'; the
	// limits count plaintext, the socket reads the tag too.
	c.SetReadLimit(maxHelloBytes + runnerpsk.TagBytes)
	hello, raw, err := s.readHello(ctx, c, ch)
	if err != nil {
		s.logger.Info("wsserver: no usable hello", "err", err)
		gb := protocolError(err)
		switch {
		case errors.Is(err, errReadBudget):
			gb = overloaded(errReadBudget.Error())
		case errors.As(err, new(badHello)):
			// The same hello is likely refused again, but a feature's
			// reason may shrink: the daemon comes back rarely, and spread.
			gb.RetryAfterMs, gb.RetrySpread = longRetryAfter, true
		}
		s.refuse(ctx, c, ch, gb)
		return nil, false, false
	}
	if gb, refused := versionGoodbye(hello.Agent); refused {
		s.refuse(ctx, c, ch, gb)
		return nil, false, false
	}
	c.SetReadLimit(int64(s.session.MaxFrameBytes) + runnerpsk.TagBytes)
	conn = s.buildConn(c, ch, auth.reply, hello, r)
	conn.tokenHash = auth.tokenHash
	conn.hello = raw
	return conn, s.tasksHashKnown(ctx, conn, hello.TasksHash), true
}

// readHello reads the first encrypted frame, which must be a hello naming its
// install. A read that times out closes the socket (the WebSocket library's
// rule), so a peer that never says hello gets no goodbye, just the close.
func (s *Server) readHello(ctx context.Context, c *websocket.Conn, ch *channel) (daemon.Hello, json.RawMessage, error) {
	rctx, cancel := context.WithTimeout(ctx, s.helloTimeout)
	defer cancel()
	typ, data, held, err := s.readFrame(rctx, c)
	if err != nil {
		return daemon.Hello{}, nil, fmt.Errorf("read hello: %w", err)
	}
	// What is kept of the hello is a copy (json.RawMessage copies).
	defer s.readBudget.Release(held)
	data, err = ch.open(typ, data)
	if err != nil {
		return daemon.Hello{}, nil, fmt.Errorf("read hello: %w", err)
	}
	var env daemon.Envelope
	if json.Unmarshal(data, &env) != nil || env.Type != daemon.TypeHello {
		return daemon.Hello{}, nil, badHello("the first frame must be a hello")
	}
	var hello daemon.Hello
	if err := json.Unmarshal(env.Data, &hello); err != nil {
		return daemon.Hello{}, nil, badHello("decode hello: " + err.Error())
	}
	if hello.InstallID == "" || len(hello.InstallID) > maxInstallIDLen {
		return daemon.Hello{}, nil, badHello("hello has no usable installId")
	}
	if len(hello.TasksHash) > maxInstallIDLen {
		return daemon.Hello{}, nil, badHello("hello's tasksHash is longer than 128 bytes")
	}
	if identitySize(hello.Agent, hello.Features) > maxIdentityBytes {
		return daemon.Hello{}, nil, badHello("hello's agent info and features are too large")
	}
	return hello, env.Data, nil
}

// MinDaemonVersion is the oldest daemon Station accepts: 1.13.0 first
// authenticates with the handshake (channel.go). Older releases send their
// token in the clear (refused by bearerGoodbye before this check) or carry a
// pre-freeze client that only looks compatible.
const MinDaemonVersion = "1.13.0"

// devDaemonVersion is what a daemon built without release metadata reports
// (plain go build or go run). It is let through so daemon development works.
const devDaemonVersion = "0.0.0-dev"

// versionGoodbye refuses a daemon older than MinDaemonVersion, or one whose
// version doesn't parse, refused=false when it is admitted. retry is false:
// the same binary is refused again, and an upgrade restarts the daemon.
func versionGoodbye(agent *daemon.AgentInfo) (gb daemon.Goodbye, refused bool) {
	v := ""
	if agent != nil {
		v = agent.Version
	}
	if v == devDaemonVersion {
		return daemon.Goodbye{}, false
	}
	sv := "v" + strings.TrimPrefix(v, "v")
	if semver.IsValid(sv) && semver.Compare(sv, "v"+MinDaemonVersion) >= 0 {
		return daemon.Goodbye{}, false
	}
	return daemon.Goodbye{
		Code:    daemon.GoodbyeCodeUnsupportedProtocol,
		Message: fmt.Sprintf("daemon version %q is not supported: Station needs RunWisp %s or newer", v, MinDaemonVersion),
	}, true
}

// badHello is a hello refused for what it says, not for a failed read.
type badHello string

func (e badHello) Error() string { return string(e) }

// askAuth asks the API to check the daemon's proof.
func (s *Server) askAuth(ctx context.Context, req msg.RunnerAuthRequest) (msg.RunnerAuthReply, error) {
	var reply msg.RunnerAuthReply
	if err := s.request(ctx, msg.TopicReqRunnerAuth, req, &reply); err != nil {
		return msg.RunnerAuthReply{}, fmt.Errorf("auth: %w", err)
	}
	return reply, nil
}

// tasksHashKnown asks the API whether the station holds the task catalog
// with this hash for the runner. Any failure says no: the daemon then syncs,
// which is always safe.
func (s *Server) tasksHashKnown(ctx context.Context, conn *WSConn, hash string) bool {
	if hash == "" {
		return false
	}
	var reply msg.RunnerTasksHashReply
	if err := s.request(ctx, msg.TopicReqRunnerTasksHash, msg.RunnerTasksHashRequest{
		OrgID: conn.OrgID, RunnerID: conn.RunnerID, Hash: hash,
	}, &reply); err != nil {
		s.logger.Warn("wsserver: tasks hash lookup", "connId", conn.ID, "err", err)
		return false
	}
	return reply.Known
}

// request is one request-reply round trip to the API.
func (s *Server) request(ctx context.Context, topic string, req, reply any) error {
	encoded, err := wire.Encode(req)
	if err != nil {
		return fmt.Errorf("encode: %w", err)
	}
	data, err := s.requester.Request(ctx, topic, encoded, s.authRequestTimeout)
	if err != nil {
		return err
	}
	return wire.Decode(data, reply)
}

// authGoodbye turns the auth outcome into the goodbye refusing the daemon,
// refused=false when it is admitted. retry is what the daemon acts on: a bad
// token stays bad until its operator changes it, everything else passes.
func authGoodbye(reply msg.RunnerAuthReply, err error) (gb daemon.Goodbye, refused bool) {
	switch {
	case err != nil, !reply.Authorized && reply.Reason == "internal_error":
		return overloaded("the station couldn't check the runner token"), true
	case !reply.Authorized:
		return daemon.Goodbye{Code: daemon.GoodbyeCodeUnauthorized, Message: "runner token rejected: " + reply.Reason}, true
	}
	return daemon.Goodbye{}, false
}

// limitReached refuses a connection past a cap. A cap frees up only as other
// connections leave, so the daemon comes back rarely, and spread out.
func limitReached(message string) daemon.Goodbye {
	return daemon.Goodbye{Code: daemon.GoodbyeCodeLimitReached, Message: message, Retry: true, RetryAfterMs: longRetryAfter, RetrySpread: true}
}

func overloaded(message string) daemon.Goodbye {
	return daemon.Goodbye{Code: daemon.GoodbyeCodeOverloaded, Message: message, Retry: true, RetryAfterMs: overloadedRetryAfter}
}

func draining() daemon.Goodbye {
	return daemon.Goodbye{Code: daemon.GoodbyeCodeDraining, Message: "the station is restarting", Retry: true, RetryAfterMs: drainRetryAfter, RetrySpread: true}
}

// refuse sends gb on a socket that never became a connection and closes it.
// ch is the socket's channel once the handshake keyed it, nil before: an
// unencrypted goodbye is one a daemon only ever retries.
func (s *Server) refuse(ctx context.Context, c *websocket.Conn, ch *channel, gb daemon.Goodbye) {
	if frame, err := encodeFrame(daemon.Envelope{Type: daemon.TypeGoodbye}, gb); err == nil {
		if ch != nil {
			_ = writeSealed(ctx, ch, frame)
		} else {
			_ = writeFrame(ctx, c, frame)
		}
	}
	status := websocket.StatusPolicyViolation
	if gb.Retry {
		status = websocket.StatusTryAgainLater
	}
	_ = c.Close(status, string(gb.Code))
}

// welcome is the frame that opens the session.
func (s *Server) welcome(conn *WSConn, tasksKnown bool) []byte {
	w := daemon.Welcome{
		ConnectionID: conn.ID,
		Features:     map[string]*daemon.FeatureStatus{},
		Heartbeat: &daemon.Heartbeat{
			IntervalMs: int(s.session.HeartbeatInterval.Milliseconds()),
			TimeoutMs:  int(s.session.HeartbeatTimeout.Milliseconds()),
		},
		StatsIntervalMs: int(s.session.StatsInterval.Milliseconds()),
		MaxFrameBytes:   s.session.MaxFrameBytes,
		// The daemon then never sends more than the read loop takes before
		// waiting on applies (awaitApplied), so it holds back instead of
		// the station's reads stalling.
		MaxUnackedUpdates: maxUnapplied,
		TasksSync:         daemon.TasksSyncModeFull,
	}
	if tasksKnown {
		w.TasksSync = daemon.TasksSyncModeNone
	}
	frame, _ := encodeFrame(daemon.Envelope{Type: daemon.TypeWelcome}, w)
	return frame
}

func (s *Server) buildConn(c *websocket.Conn, ch *channel, reply msg.RunnerAuthReply, hello daemon.Hello, r *http.Request) *WSConn {
	now := s.clock.Now().UTC()
	instance := hello.InstallID
	conn := &WSConn{
		ID:           ulid.Make().String(),
		OrgID:        reply.OrgID,
		RunnerID:     reply.RunnerID,
		Fingerprint:  &instance,
		IP:           nilIfBlank(s.clientIP(r)),
		ConnectedAt:  now,
		tokenExpires: reply.ExpiresAt,
		origin:       s.origin(r),
		ws:           c,
		ch:           ch,
		send:         make(chan []byte, s.sendBufferSize),
		pending:      map[string]*pending{},
		ackKick:      make(chan struct{}, 1),
	}
	conn.identify(hello.Agent, hello.Features)
	return conn
}
