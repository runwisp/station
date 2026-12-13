package wsserver

import (
	"maps"
	"slices"
	"time"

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
// and closed: it is either a socket the daemon already gave up on (so it
// never reads the goodbye), or a second host running a copy of the same
// install. The goodbye says not to come back: with a retry, two such hosts
// would push each other off forever. ok=false, and conn not added, when the
// runner already has maxConnsPerRunner other connections or its org
// maxConnsPerOrg.
//
// Remaining risk with two hosts sharing an install id: the newcomer adopts
// the runs the displaced host was running (same fingerprint), and its hello
// inventory, which can't list them, then crashes them missing-from-inventory
// while that host may still be running them; a retry can start on the
// newcomer meanwhile. Skipping those rows in the inventory check isn't safe:
// adoption may already have merged them with the newcomer's own, and a run
// without a timeout would then hold its slot forever. The displaced host
// doesn't reconnect, so its runs could never report anyway.
//
// ok=false too when conn's token or org was closed by CloseRunner or
// CloseOrg within revokedFor: its auth reply may predate the revoke, and
// the check runs under the same lock CloseRunner snapshots under, so conn is
// either closed by it or refused here.
func (s *Server) add(conn *WSConn) (ok bool) {
	s.mu.Lock()
	if s.isRevokedLocked(conn) {
		s.mu.Unlock()
		return false
	}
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
			Code: daemon.GoodbyeCodeDuplicateInstall,
			Message: "a newer connection with this daemon's install id replaced this one: " +
				"another host uses the same install id (a copied data directory?); give each host its own",
		}, "duplicate-install")
	}
	return true
}

func sameInstance(a, b *WSConn) bool {
	return a.Fingerprint != nil && b.Fingerprint != nil && *a.Fingerprint == *b.Fingerprint
}

// remove drops conn from the station's connection maps. The runner's other
// connections stay.
func (s *Server) remove(conn *WSConn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.connections[conn.ID]; ok {
		delete(s.connections, conn.ID)
		if s.metrics != nil {
			s.metrics.HubWSConnections.Dec()
		}
		if s.orgConns[conn.OrgID]--; s.orgConns[conn.OrgID] <= 0 {
			delete(s.orgConns, conn.OrgID)
			// The done reports are best-effort publishes, so a full
			// mailbox can lose one and leave its count behind for good;
			// enough of those would hold the org's read loops forever.
			// With no connection left nothing waits on the count: start
			// it over (reports still in flight only drive it to zero).
			delete(s.unapplied, conn.OrgID)
		}
	}
	rk := runnerKey(conn.OrgID, conn.RunnerID)
	if m := s.byRunner[rk]; m != nil {
		delete(m, conn.ID)
		if len(m) == 0 {
			delete(s.byRunner, rk)
		}
	}
}

// lookup finds a connection by id (returns nil if absent).
func (s *Server) lookup(connectionID string) *WSConn {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.connections[connectionID]
}

// runnerConns returns every live connection of a runner, newest first
// (domain.NewestConnectionFirst).
func (s *Server) runnerConns(orgID, runnerID string) []*WSConn {
	s.mu.RLock()
	conns := slices.Collect(maps.Values(s.byRunner[runnerKey(orgID, runnerID)]))
	s.mu.RUnlock()
	// ID and ConnectedAt never change after add, so sorting outside the lock
	// is safe.
	slices.SortFunc(conns, func(a, b *WSConn) int {
		return domain.NewestConnectionFirst(a.ConnectedAt, a.ID, b.ConnectedAt, b.ID)
	})
	return conns
}

// RunnerConns returns the IDs of every live connection of a runner, newest
// first; nil when the runner is not connected.
func (s *Server) RunnerConns(orgID, runnerID string) []string {
	var ids []string
	for _, c := range s.runnerConns(orgID, runnerID) {
		ids = append(ids, c.ID)
	}
	return ids
}

// FingerprintConn returns the newest live connection of a runner from the
// daemon install with this fingerprint (its instance id). A daemon keeps it
// across reconnects, so this finds the daemon that ran an execution after its
// connection changed.
func (s *Server) FingerprintConn(orgID, runnerID, fingerprint string) (string, bool) {
	for _, c := range s.runnerConns(orgID, runnerID) {
		if c.Fingerprint != nil && *c.Fingerprint == fingerprint {
			return c.ID, true
		}
	}
	return "", false
}

// CloseOrg closes every open connection of orgID, for an org that was
// deleted. Each handler's deferred cleanup then unregisters it as usual.
func (s *Server) CloseOrg(orgID string) {
	s.mu.Lock()
	s.revokeLocked("org\x00" + orgID)
	var conns []*WSConn
	for _, c := range s.connections {
		if c.OrgID == orgID {
			conns = append(conns, c)
		}
	}
	s.mu.Unlock()
	for _, c := range conns {
		go s.closeWith(c, revoked("this runner's organization was deleted"), msg.DisconnectReasonOrgDeleted)
	}
}

// CloseRunner closes runnerID's connections that authenticated with
// tokenHash (all of them when tokenHash is empty), for a revoked token or a
// deleted runner. The daemon is told not to come back with that token. Each
// handler's deferred cleanup unregisters it with reason.
func (s *Server) CloseRunner(orgID, runnerID, tokenHash, reason string) {
	s.mu.Lock()
	// Only a token is remembered: runner ids are chosen by users and may be
	// reused right away, so DeleteRunner also revokes each token by hash.
	if tokenHash != "" {
		s.revokeLocked("token\x00" + tokenHash)
	}
	conns := slices.Collect(maps.Values(s.byRunner[runnerKey(orgID, runnerID)]))
	s.mu.Unlock()
	for _, c := range conns {
		if tokenHash != "" && c.tokenHash != tokenHash {
			continue
		}
		go s.closeWith(c, revoked("this runner token was revoked or its runner deleted"), reason)
	}
}

// revokedFor is how long a revoke keeps refusing connections that were
// mid-handshake: past the auth request and hello timeouts, with slack for
// the disconnect command's trip over the bus. Later handshakes are refused
// by the auth itself (row deleted, cache entry dropped).
func (s *Server) revokedFor() time.Duration {
	return s.authRequestTimeout + s.helloTimeout + time.Minute
}

// revokeLocked records key as revoked now and prunes entries past
// revokedFor. Callers hold s.mu.
func (s *Server) revokeLocked(key string) {
	now := s.clock.Now()
	for k, at := range s.revoked {
		if now.Sub(at) > s.revokedFor() {
			delete(s.revoked, k)
		}
	}
	s.revoked[key] = now
}

func (s *Server) isRevoked(conn *WSConn) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.isRevokedLocked(conn)
}

func (s *Server) isRevokedLocked(conn *WSConn) bool {
	now := s.clock.Now()
	for _, k := range []string{"token\x00" + conn.tokenHash, "org\x00" + conn.OrgID} {
		if at, ok := s.revoked[k]; ok && now.Sub(at) <= s.revokedFor() {
			return true
		}
	}
	return false
}

func revoked(message string) daemon.Goodbye {
	return daemon.Goodbye{Code: daemon.GoodbyeCodeRevoked, Message: message}
}
