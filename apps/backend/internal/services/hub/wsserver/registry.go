package wsserver

import (
	"maps"
	"slices"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/protocol/daemon"
)

// This file holds the hub's own view of its open sockets: the connections map
// (by connection id) and the runner index the router and forwarder resolve
// runner-addressed commands through. A runner can have several daemons
// connected at once, each with its own connection.

func runnerKey(orgID, runnerID string) string {
	return orgID + ":" + runnerID
}

// maxConnsPerRunner caps one runner token's live connections (replaced
// copies of the same install not counted): every connection holds hub
// memory and goroutines, and a leaked token shouldn't let one org fill the
// station with sockets.
const maxConnsPerRunner = 256

// maxConnsPerOrg caps one org's live connections, so one account can't hold
// most of the station's sockets (and their share of the read budget, see
// readbudget.go). Twice the API's 5,000-runner cap per org: one daemon per
// runner fits with room to spare.
const maxConnsPerOrg = 10_000

// add inserts conn into the station's connection maps. An older connection
// of the same daemon install (same runner and instance id) is told goodbye
// and closed: it is either a socket the daemon already gave up on, or a
// second host running a copy of the same install. ok=false, and conn not
// added, when the runner already has maxConnsPerRunner other connections
// or its org maxConnsPerOrg.
func (s *Server) add(conn *WSConn) (ok bool) {
	s.mu.Lock()
	rk := runnerKey(conn.OrgID, conn.RunnerID)
	var older []*WSConn
	for _, c := range s.byRunner[rk] {
		if sameInstance(c, conn) {
			older = append(older, c)
		}
	}
	if len(s.byRunner[rk])-len(older) >= maxConnsPerRunner || s.orgConns[conn.OrgID]-len(older) >= maxConnsPerOrg {
		s.mu.Unlock()
		return false
	}
	s.connections[conn.ID] = conn
	if s.byRunner[rk] == nil {
		s.byRunner[rk] = map[string]*WSConn{}
	}
	s.byRunner[rk][conn.ID] = conn
	s.orgConns[conn.OrgID]++
	if s.metrics != nil {
		s.metrics.HubWSConnections.Inc()
	}
	s.mu.Unlock()
	for _, c := range older {
		go s.closeWith(c, daemon.Goodbye{
			Code:         daemon.GoodbyeCodeDuplicateInstance,
			Message:      "a newer connection from this daemon install replaced this one",
			Retry:        true,
			RetryAfterMs: duplicateRetryAfter,
		}, "duplicate-instance")
	}
	return true
}

func sameInstance(a, b *WSConn) bool {
	return a.Fingerprint != nil && b.Fingerprint != nil && *a.Fingerprint == *b.Fingerprint
}

