package wsserver

import (
	"context"
	"encoding/json"
	"errors"
	"runtime/debug"
	"time"

	"github.com/coder/websocket"

	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/metrics"
	"github.com/runwisp/station-backend/internal/protocol/daemon"
)

func (s *Server) readLoop(ctx context.Context, conn *WSConn) {
	for {
		typ, data, held, err := s.readFrame(ctx, conn.ws)
		if errors.Is(err, errReadBudget) {
			s.closeWith(conn, overloaded(err.Error()), "read-budget")
			return
		}
		if err != nil {
			conn.setReason(s.classifyReadError(err))
			return
		}
		data, err = conn.ch.open(typ, data)
		if err != nil {
			s.readBudget.Release(held)
			s.logger.Warn("wsserver: closing", "connId", conn.ID, "err", err)
			conn.setReason("decrypt-error")
			_ = conn.ws.CloseNow()
			return
		}
		// Any inbound frame proves the peer is alive, whatever its type.
		conn.lastReceivedMs.Store(s.clock.Now().UnixMilli())
		s.throttle(ctx, conn)
		s.handleFrame(ctx, conn, data)
		s.readBudget.Release(held)
	}
}

// maxFramesPerSecond is how many frames one connection may have handled per
// second. Far above a busy daemon's updates and log streams; a daemon past it
// is flooding, and every frame may cost the shared database a write.
const maxFramesPerSecond = 1000

// throttle holds the read loop once conn has used up the current second's
// frames, until the next second. Holding rather than dropping keeps every
// frame (updates must not be lost) while TCP backpressure slows the daemon.
func (s *Server) throttle(ctx context.Context, conn *WSConn) {
	now := s.clock.Now()
	if now.Sub(conn.windowStart) >= time.Second {
		conn.windowStart, conn.windowFrames = now, 0
	}
	conn.windowFrames++
	if conn.windowFrames <= maxFramesPerSecond {
		return
	}
	t := s.clock.NewTimer(time.Second - now.Sub(conn.windowStart))
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C():
	}
	conn.windowStart, conn.windowFrames = s.clock.Now(), 1
}

// handleFrame dispatches one text frame. A panic in its handling is logged
// with its stack and the frame dropped: one bad frame must not take the whole
// station down.
func (s *Server) handleFrame(ctx context.Context, conn *WSConn, data []byte) {
	defer func() {
		if r := recover(); r != nil {
			s.logger.Error("wsserver: frame handler panicked",
				"connId", conn.ID, "panic", r, "stack", string(debug.Stack()))
		}
	}()
	s.flushStartupAlerts(conn)
	var env daemon.Envelope
	if err := json.Unmarshal(data, &env); err != nil || env.Type == "" {
		s.logger.Warn("wsserver: undecodable frame", "connId", conn.ID, "err", err)
		return
	}
	if s.metrics != nil {
		s.metrics.HubInboundFrames.WithLabelValues(metrics.NormalizeInboundFrameType(env.Type)).Inc()
	}
	switch {
	case env.Type == daemon.TypeResult:
		s.resolve(conn, env)
		return
	case env.ReplyTo != "":
		s.stream(conn, env)
		return
	}
	switch env.Type {
	case daemon.TypePing:
		s.handlePing(ctx, conn)
	case daemon.TypeAgentStats:
		s.recordStats(ctx, conn, env.Data)
	case daemon.TypeAgentUpdate:
		s.handleAgentUpdate(ctx, conn, env.Data)
	case daemon.TypeServiceStatus:
		// Latest supervisor snapshot: kept in the live registry, no DB write.
		s.recordServiceStatus(ctx, conn, env.Data)
	case daemon.TypeExecutionUpdate:
		s.handleUpdate(ctx, conn, env)
	case daemon.TypeGoodbye:
		var gb daemon.Goodbye
		_ = json.Unmarshal(env.Data, &gb)
		s.logger.Info("wsserver: daemon said goodbye", "connId", conn.ID, "code", gb.Code, "message", gb.Message)
		conn.setReason(msg.DisconnectReasonGoodbye)
	case daemon.TypeHello:
		s.logger.Warn("wsserver: hello after the handshake, ignored", "connId", conn.ID)
	default:
		s.handleOther(conn, env)
	}
}

// handleOther forwards a frame the transport has no case for. A command
// gets `unsupported` when it requires a feature (the station understands
// none) or nothing here handles it; any other frame type is ignored.
func (s *Server) handleOther(conn *WSConn, env daemon.Envelope) {
	if env.ID != "" && len(env.Requires) > 0 {
		s.unsupported(conn, env, "the station doesn't support "+env.Requires[0])
		return
	}
	err := s.forward(conn, InboundFrame{Type: env.Type, ID: env.ID, Data: env.Data})
	if env.ID != "" && errors.Is(err, ErrUnhandled) {
		s.unsupported(conn, env, "the station doesn't understand "+env.Type)
	}
}

// forward hands the frame to the installed inbound handler, filling in the
// connection it came from. ErrUnhandled when none is installed.
func (s *Server) forward(conn *WSConn, f InboundFrame) error {
	h := s.inbound.Load()
	if h == nil {
		return ErrUnhandled
	}
	f.ConnectionID, f.OrgID, f.RunnerID = conn.ID, conn.OrgID, conn.RunnerID
	if conn.Fingerprint != nil {
		f.Fingerprint = *conn.Fingerprint
	}
	return (*h)(f)
}

// classifyReadError turns a readLoop error into a disconnect reason, telling
// routine lifecycle from genuine faults.
func (s *Server) classifyReadError(err error) string {
	if s.closed.Load() {
		return "server-shutdown"
	}
	switch websocket.CloseStatus(err) {
	case websocket.StatusNormalClosure, websocket.StatusGoingAway:
		return msg.DisconnectReasonClientClosed
	}
	return "read-error"
}

func (s *Server) writeLoop(ctx context.Context, conn *WSConn) {
	for {
		select {
		case <-ctx.Done():
			return
		case data := <-conn.send:
			writeCtx, cancel := context.WithTimeout(ctx, DefaultWriteTimeout)
			err := conn.ch.write(writeCtx, data)
			cancel()
			if err != nil {
				conn.setReason("write-error")
				return
			}
		}
	}
}

// watchdog closes a connection silent for longer than the heartbeat timeout
// (the daemon pings every heartbeat interval, so a live one never is) or
// whose runner token has expired, and expires commands whose result is
// overdue.
func (s *Server) watchdog(ctx context.Context, conn *WSConn) {
	timer := s.clock.NewTimer(s.watchdogInterval)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C():
			now := s.clock.Now()
			conn.expirePending(now)
			if !conn.tokenExpires.IsZero() && !now.Before(conn.tokenExpires) {
				s.closeWith(conn, daemon.Goodbye{Code: daemon.GoodbyeCodeUnauthorized, Message: "runner token rejected: expired"}, msg.DisconnectReasonTokenExpired)
				return
			}
			idle := now.Sub(time.UnixMilli(conn.lastReceivedMs.Load()))
			if idle > s.session.HeartbeatTimeout {
				s.logger.Warn("wsserver: daemon silent past the heartbeat timeout, closing",
					"connId", conn.ID, "runnerId", conn.RunnerID, "orgId", conn.OrgID, "idle", idle)
				conn.setReason(msg.DisconnectReasonPingTimeout)
				// CloseNow: a peer this quiet won't answer a close handshake.
				_ = conn.ws.CloseNow()
				return
			}
			timer.Reset(s.watchdogInterval)
		}
	}
}

// closeWith sends the last ack and gb to the connection and closes it,
// recording reason. The writes are bounded, so a stuck peer only gets the
// close. They bypass the send queue, whose frames the close drops.
func (s *Server) closeWith(conn *WSConn, gb daemon.Goodbye, reason string) {
	conn.setReason(reason)
	ctx, cancel := context.WithTimeout(context.Background(), goodbyeWriteTimeout)
	defer cancel()
	if ack, _, _ := conn.takeAck(); ack != nil {
		_ = conn.ch.write(ctx, ack)
	}
	if frame, err := encodeFrame(daemon.Envelope{Type: daemon.TypeGoodbye}, gb); err == nil {
		_ = conn.ch.write(ctx, frame)
	}
	_ = conn.ws.CloseNow()
}
