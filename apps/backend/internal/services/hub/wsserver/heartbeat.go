package wsserver

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/runwisp/station-backend/internal/platform/ptr"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/protocol/daemon"
)

// heartbeatWriteInterval is the least time between two registry heartbeat
// writes for one connection: a ping more often than this only refreshes the
// socket's own idle clock. The live record's TTL (RUNWISP_HUB_CONNECTION_TTL)
// must exceed the heartbeat interval plus this.
const heartbeatWriteInterval = 25 * time.Second

// heartbeat refreshes conn's live registry record unless the last write is
// younger than heartbeatWriteInterval (force skips that check). No DB write.
func (s *Server) heartbeat(conn *WSConn, force bool) {
	now := s.clock.Now().UnixMilli()
	if last := conn.lastHeartbeatWriteMs.Load(); !force && last != 0 && now-last < heartbeatWriteInterval.Milliseconds() {
		return
	}
	s.registry.Heartbeat(conn.snapshot())
	conn.lastHeartbeatWriteMs.Store(now)
}

// pongFrame is the heartbeat reply.
var pongFrame, _ = encodeFrame(daemon.Envelope{Type: daemon.TypePong}, nil)

func (s *Server) handlePing(conn *WSConn) {
	if s.dropped != nil && conn.tokenHash != "" && s.dropped(conn.tokenHash) {
		s.CloseRunner(conn.OrgID, conn.RunnerID, conn.tokenHash, msg.DisconnectReasonTokenRevoked)
		return
	}
	s.heartbeat(conn, false)
	select {
	case conn.send <- pongFrame:
	default:
	}
}

// handleAgentUpdate applies what changed about the daemon mid-session (its
// version, features, labels or run limit) and republishes its live record.
func (s *Server) handleAgentUpdate(conn *WSConn, data json.RawMessage) {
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
	s.heartbeat(conn, true)
}

// recordStats stores the daemon's latest host snapshot (agent:stats) in the
// live registry, with its identity from the handshake. Never a DB write.
func (s *Server) recordStats(conn *WSConn, data json.RawMessage) {
	var st daemon.AgentStats
	if err := json.Unmarshal(data, &st); err != nil {
		s.logger.Warn("wsserver: decode agent:stats", "connId", conn.ID, "err", err)
		return
	}
	agent := conn.agentInfo()
	host, self := ptr.Deref(st.Host), ptr.Deref(st.Daemon)
	// Stats are kept per connection: several daemons can connect as the same
	// runner, each with its own host.
	s.registry.SetSystemStats(conn.OrgID, conn.RunnerID, domain.SystemStats{
		ConnectionID: conn.ID,
		InstanceName: agent.Name,
		CPUUsage:     cpuPercent(host),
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

// cpuPercent is the machine's CPU use; a daemon too old to measure it
// (before 1.16) shows its load instead.
func cpuPercent(host daemon.HostStats) float64 {
	if host.CpuPercent != nil {
		return min(max(*host.CpuPercent, 0), 100)
	}
	return loadPercent(host.Load1, host.CpuCores)
}

// loadPercent shows a load average as the share of cores busy, capped at 100.
// 0 when the daemon can't measure load.
func loadPercent(load1 *float64, cores int) float64 {
	if load1 == nil || cores <= 0 {
		return 0
	}
	return min(*load1*100/float64(cores), 100)
}

// percent is part of whole in percent, 0 when whole is unknown.
func percent(part, whole int64) float64 {
	if whole <= 0 {
		return 0
	}
	return float64(part) * 100 / float64(whole)
}
