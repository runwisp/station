package wsserver

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/runwisp/station-backend/internal/platform/ptr"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/protocol/daemon"
)

// registryWriteTimeout bounds the connection-registry writes issued from the
// read loop (heartbeat, stats, service status). Without a bound, a stalled
// write wedges the read goroutine, and with it everything the daemon sends.
const registryWriteTimeout = 3 * time.Second

// boundedRegistryWrite runs fn with a short deadline derived from ctx, a
// defensive bound so a slow registry update can never wedge the read loop.
func (s *Server) boundedRegistryWrite(ctx context.Context, fn func(context.Context) error) error {
	wctx, cancel := context.WithTimeout(ctx, registryWriteTimeout)
	defer cancel()
	return fn(wctx)
}

// heartbeatWriteInterval is the least time between two registry heartbeat
// writes for one connection: a ping more often than this only refreshes the
// socket's own idle clock. The live record's TTL (RUNWISP_HUB_CONNECTION_TTL)
// must exceed the heartbeat interval plus this.
const heartbeatWriteInterval = 25 * time.Second

// heartbeat refreshes conn's live registry record unless the last successful
// write is younger than heartbeatWriteInterval (force skips that check). A
// failed write is not recorded, so the next ping retries it. No DB write.
func (s *Server) heartbeat(ctx context.Context, conn *WSConn, force bool) error {
	now := s.clock.Now().UnixMilli()
	if last := conn.lastHeartbeatWriteMs.Load(); !force && last != 0 && now-last < heartbeatWriteInterval.Milliseconds() {
		return nil
	}
	if err := s.boundedRegistryWrite(ctx, func(c context.Context) error {
		return s.registry.Heartbeat(c, conn.snapshot())
	}); err != nil {
		return err
	}
	conn.lastHeartbeatWriteMs.Store(now)
	return nil
}

// pongFrame is the heartbeat reply.
var pongFrame, _ = encodeFrame(daemon.Envelope{Type: daemon.TypePong}, nil)

func (s *Server) handlePing(ctx context.Context, conn *WSConn) {
	if s.dropped != nil && conn.tokenHash != "" && s.dropped(conn.tokenHash) {
		s.CloseRunner(conn.OrgID, conn.RunnerID, conn.tokenHash, msg.DisconnectReasonTokenRevoked)
		return
	}
	if err := s.heartbeat(ctx, conn, false); err != nil {
		s.logger.Warn("registry heartbeat", "connId", conn.ID, "err", err)
	}
	select {
	case conn.send <- pongFrame:
	default:
	}
}

// handleAgentUpdate applies what changed about the daemon mid-session (its
// version, features, labels or run limit) and republishes its live record.
func (s *Server) handleAgentUpdate(ctx context.Context, conn *WSConn, data json.RawMessage) {
	var up daemon.AgentUpdate
	if err := json.Unmarshal(data, &up); err != nil {
		s.logger.Warn("wsserver: decode agent:update", "connId", conn.ID, "err", err)
		return
	}
	if identitySize(up.Agent, up.Features) > maxIdentityBytes {
		s.logger.Warn("wsserver: oversized agent:update, dropping", "connId", conn.ID)
		return
	}
	conn.identify(up.Agent, up.Features)
	if err := s.heartbeat(ctx, conn, true); err != nil {
		s.logger.Warn("registry heartbeat (agent update)", "connId", conn.ID, "err", err)
	}
}

// recordStats stores the daemon's latest host snapshot (agent:stats) in the
// live registry, with its identity from the handshake. Best-effort: a failure
// is logged and dropped. Never a DB write.
func (s *Server) recordStats(ctx context.Context, conn *WSConn, data json.RawMessage) {
	var st daemon.AgentStats
	if err := json.Unmarshal(data, &st); err != nil {
		s.logger.Warn("wsserver: decode agent:stats", "connId", conn.ID, "err", err)
		return
	}
	agent := conn.agentInfo()
	host, self := ptr.Deref(st.Host), ptr.Deref(st.Daemon)
	// Stats are kept per connection: several daemons can connect as the same
	// runner, each with its own host.
	if err := s.boundedRegistryWrite(ctx, func(c context.Context) error {
		return s.registry.SetSystemStats(c, conn.OrgID, conn.RunnerID, domain.SystemStats{
			ConnectionID: conn.ID,
			InstanceName: agent.Name,
			CPUUsage:     loadPercent(host.Load1, host.CpuCores),
			MemUsage:     percent(host.MemUsedBytes, host.MemTotalBytes),
			MemTotal:     host.MemTotalBytes,
			MemUsed:      host.MemUsedBytes,
			CPUCores:     host.CpuCores,
			Uptime:       formatUptime(self.UptimeMs),
			Version:      agent.Version,
			Host:         agent.Host,
			OS:           agent.Os,
			Arch:         agent.Arch,
		})
	}); err != nil {
		s.logger.Warn("wsserver: record system stats", "connId", conn.ID, "err", err)
	}
}

// formatUptime renders the two largest units, the way the dashboard writes
// durations ("3m", "2h 5m", "4d 3h"), not Go's "3m0s".
func formatUptime(ms int64) string {
	s := ms / 1000
	d, h, m := s/86400, s/3600%24, s/60%60
	switch {
	case d > 0:
		return fmt.Sprintf("%dd %dh", d, h)
	case h > 0:
		return fmt.Sprintf("%dh %dm", h, m)
	case m > 0:
		return fmt.Sprintf("%dm", m)
	default:
		return fmt.Sprintf("%ds", s)
	}
}

// percent is part of whole in percent, 0 when whole is unknown.
// loadPercent shows a load average as the share of cores busy, capped at 100:
// the CPU figure the dashboard has. 0 when the daemon can't measure load.
func loadPercent(load1 *float64, cores int) float64 {
	if load1 == nil || cores <= 0 {
		return 0
	}
	return min(*load1*100/float64(cores), 100)
}

func percent(part, whole int64) float64 {
	if whole <= 0 {
		return 0
	}
	return float64(part) * 100 / float64(whole)
}
