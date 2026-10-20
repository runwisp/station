package wsserver

import (
	"context"
	"encoding/json"
	"errors"
	"runtime/debug"
	"time"

	"github.com/coder/websocket"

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
		// Any inbound frame proves the peer is alive, whatever its type.
		conn.lastReceivedMs.Store(s.clock.Now().UnixMilli())
		if typ == websocket.MessageText { // binary frames are reserved
			s.throttle(ctx, conn)
			s.handleFrame(ctx, conn, data)
		}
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
		conn.setReason("client-goodbye")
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

