package wsserver

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"time"

	"github.com/runwisp/station-backend/internal/platform/ptr"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/protocol/daemon"
)

// recordServiceStatus decodes a daemon service:status frame and stores the
// latest snapshot for the reporting runner's service. Best-effort, like
// recordStats: any failure is logged and dropped so it can't disrupt the
// read loop. A state a newer daemon adds is stored verbatim. The snapshot is keyed by the
// service's domain.ServiceRef.Key; a DB-free Hub leaves the mapping to a
// station task to the API layer.
func (s *Server) recordServiceStatus(ctx context.Context, conn *WSConn, data []byte) {
	// The counts below bound how many statuses are kept, this their size: the
	// frame is held as is for a startup alert, and a 4 MB task name kept per
	// service would add up to gigabytes.
	if len(data) > maxServiceStatusBytes {
		s.logger.Warn("wsserver: oversized service:status, dropping", "connId", conn.ID, "bytes", len(data))
		return
	}
	var raw daemon.ServiceStatus
	if err := json.Unmarshal(data, &raw); err != nil {
		s.logger.Warn("wsserver: decode service:status", "connId", conn.ID, "err", err)
		return
	}
	// A station-declared service reports its task ID, a TOML-synced one its
	// name, never both.
	ref := domain.ServiceRef{TaskID: raw.TaskID, TaskName: raw.TaskName}
	if !ref.Valid() || len(raw.TaskID)+len(raw.TaskName) > maxServiceFieldLen || len(raw.State) > maxServiceFieldLen {
		return
	}
	taskID := ref.Key()
	// A daemon reports the services it runs; one inventing services, or
	// instances, by the thousand must not grow the station's memory with them.
	from := serviceReporter(conn)
	if raw.State == daemon.ServiceStateRemoved {
		delete(conn.serviceStates, taskID)
		delete(conn.startupAlerts, taskID)
		delete(conn.alerted, taskID)
		s.writeServiceStatus(ctx, conn, from, domain.ServiceStatus{TaskID: taskID, State: domain.ServiceStateRemoved})
		return
	}
	prev, seen := conn.serviceStates[taskID]
	if !seen && len(conn.serviceStates) >= maxServicesPerConn {
		s.logger.Warn("wsserver: too many services on one connection, dropping a status",
			"connId", conn.ID, "max", maxServicesPerConn)
		return
	}
	// The counts cover every instance reported, before the cap below.
	desired, running := len(raw.Instances), 0
	for _, in := range raw.Instances {
		if in.State == daemon.ServiceInstanceStateRunning {
			running++
		}
	}
	raw.Instances = raw.Instances[:min(len(raw.Instances), maxServiceInstances)]
	raw.Instances = slices.DeleteFunc(raw.Instances, func(in daemon.ServiceInstance) bool {
		return len(in.State) > maxServiceFieldLen || (in.ExecutionID != "" && !domain.ValidExecutionID(in.ExecutionID))
	})
	// The previous state is this socket's last report of the service. A
	// connection's snapshots go with it, so a reconnect starts with no edge
	// and re-reporting a known state does not alert.
	alert := seen && serviceAlertEdge(domain.ServiceState(prev), domain.ServiceState(raw.State))
	switch {
	case domain.ServiceState(raw.State) == domain.ServiceStateDegraded && (alert || conn.startupAlerts[taskID] != nil):
		if s.clock.Since(conn.ConnectedAt) < serviceStartupGrace {
			// A daemon that just connected is still starting its instances,
			// and a service passes through degraded on its way to running.
			// Hold the alert; flushStartupAlerts raises it if the service
			// is still degraded when the grace ends.
			if conn.startupAlerts == nil {
				conn.startupAlerts = map[string][]byte{}
			}
			conn.startupAlerts[taskID] = data
			alert = false
		}
	default:
		delete(conn.startupAlerts, taskID)
	}
	switch {
	case alert && s.alertAllowed(conn, taskID):
		s.forwardAlert(conn, taskID, data)
	case conn.alerted[taskID] && domain.ServiceState(raw.State) == domain.ServiceStateRunning:
		// The all-clear for an alert this socket raised. It needs no rate
		// limit of its own: each follows an alert, and alerts are limited.
		delete(conn.alerted, taskID)
		_ = s.forward(conn, InboundFrame{Type: daemon.TypeServiceStatus, Data: data})
	}
	if conn.serviceStates == nil {
		conn.serviceStates = map[string]string{}
	}
	conn.serviceStates[taskID] = string(raw.State)
	instances := make([]domain.ServiceInstanceStatus, len(raw.Instances))
	for i, in := range raw.Instances {
		instances[i] = domain.ServiceInstanceStatus{
			Index:        in.Instance,
			State:        domain.ServiceInstanceState(in.State),
			PID:          ptr.Deref(in.Pid),
			StartedAt:    daemon.TimeFromMs(in.StartedAt),
			RestartCount: in.RestartCount,
			StartFails:   new(in.StartFails),
			LastExitCode: in.LastExitCode,
			LastSignal:   Signal(in.LastSignal),
			ExecutionID:  in.ExecutionID,
		}
	}
	s.writeServiceStatus(ctx, conn, from, domain.ServiceStatus{
		TaskID:           taskID,
		State:            domain.ServiceState(raw.State),
		DesiredInstances: desired,
		RunningInstances: running,
		Instances:        instances,
	})
}

func (s *Server) writeServiceStatus(ctx context.Context, conn *WSConn, from domain.ServiceReporter, st domain.ServiceStatus) {
	if err := s.boundedRegistryWrite(ctx, func(c context.Context) error {
		return s.registry.SetServiceStatus(c, conn.OrgID, conn.RunnerID, from, st)
	}); err != nil {
		s.logger.Warn("wsserver: record service status", "connId", conn.ID, "err", err)
	}
}

// maxServicesPerConn bounds the services one connection may report,
// maxServiceInstances the instances kept per service, maxServiceStatusBytes
// one frame and maxServiceFieldLen a task name or state in it: far above any
// real supervisor, low enough that a misbehaving daemon can't exhaust memory.
const (
	maxServicesPerConn    = 1024
	maxServiceInstances   = 256
	maxServiceStatusBytes = 64 << 10
	maxServiceFieldLen    = 255
)

// serviceAlertGap is the least time between two alerts for one service on a
// connection, and maxAlertsPerMinute caps a connection's alerts: every alert
// queues a notification on the queue every org shares, and a daemon flipping
// a service in and out of fatal could otherwise queue hundreds a second. An
// alert this drops repeats one already sent (only bad edges alert). The
// all-clears add at most one per alert sent.
const (
	serviceAlertGap    = time.Minute
	maxAlertsPerMinute = 60
)

// alertAllowed counts an alert for taskID against conn's limits. Read-loop
// only, like serviceStates.
func (s *Server) alertAllowed(conn *WSConn, taskID string) bool {
	now := s.clock.Now()
	if last, ok := conn.lastAlert[taskID]; ok && now.Sub(last) < serviceAlertGap {
		return false
	}
	if now.Sub(conn.alertWindow) >= time.Minute {
		conn.alertWindow, conn.alerts = now, 0
	}
	if conn.alerts >= maxAlertsPerMinute {
		return false
	}
	conn.alerts++
	if conn.lastAlert == nil {
		conn.lastAlert = map[string]time.Time{}
	}
	conn.lastAlert[taskID] = now // bounded by maxServicesPerConn, like serviceStates
	return true
}

// serviceStartupGrace is how long after a daemon connects a service may sit
// in degraded before it alerts: the daemon starts every instance on connect.
const serviceStartupGrace = 60 * time.Second

// flushStartupAlerts raises the degraded alerts held during conn's startup
// grace for services still degraded once it is over. It runs from the read
// loop on every frame (the daemon's pings keep coming), so conn's alert state
// stays single-goroutine.
func (s *Server) flushStartupAlerts(conn *WSConn) {
	if len(conn.startupAlerts) == 0 || s.clock.Since(conn.ConnectedAt) < serviceStartupGrace {
		return
	}
	for taskID, data := range conn.startupAlerts {
		if conn.serviceStates[taskID] == string(domain.ServiceStateDegraded) {
			s.forwardAlert(conn, taskID, data)
		}
	}
	conn.startupAlerts = nil
}

// forwardAlert hands a service's fatal or degraded alert on, and remembers
// it so the service running again forwards the all-clear.
func (s *Server) forwardAlert(conn *WSConn, taskID string, data []byte) {
	_ = s.forward(conn, InboundFrame{Type: daemon.TypeServiceStatus, Data: data})
	if conn.alerted == nil {
		conn.alerted = map[string]bool{}
	}
	conn.alerted[taskID] = true // bounded by maxServicesPerConn, like serviceStates
}

// serviceReporter identifies conn's daemon across reconnects by its
// fingerprint (its connection id without one). The registry labels it by the
// host conn's pings report.
func serviceReporter(conn *WSConn) domain.ServiceReporter {
	key := conn.ID
	if conn.Fingerprint != nil && *conn.Fingerprint != "" {
		key = *conn.Fingerprint
	}
	return domain.ServiceReporter{Key: key, ConnectionID: conn.ID}
}

// serviceAlertEdge reports whether a service moving from prev to cur alerts:
// into fatal from anything else, into degraded from anything but fatal (that
// is a recovery under way, not a new problem).
func serviceAlertEdge(prev, cur domain.ServiceState) bool {
	switch cur {
	case domain.ServiceStateFatal:
		return prev != domain.ServiceStateFatal
	case domain.ServiceStateDegraded:
		return prev != domain.ServiceStateDegraded && prev != domain.ServiceStateFatal
	}
	return false
}

// Signal is sig when it is a signal name as the spec allows it
// (^SIG[A-Z0-9+-]+$, at most 32 bytes), else "": a daemon's text is stored
// and shown, and an invalid one is dropped rather than refusing its frame.
func Signal(sig string) string {
	if len(sig) > 32 || !signalName.MatchString(sig) {
		return ""
	}
	return sig
}

var signalName = regexp.MustCompile(`^SIG[A-Z0-9+-]+$`)
