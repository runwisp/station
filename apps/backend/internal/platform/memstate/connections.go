package memstate

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
)

// connDefaultTTL is how long a live record survives without a heartbeat
// (daemon beats every 30s → 90s allows three misses).
const connDefaultTTL = 90 * time.Second

// AuditRepo is the per-org audit-row write surface (connect/disconnect rows in
// runner_connections). *orgrepo.Repo satisfies it.
type AuditRepo interface {
	InsertRunnerConnection(ctx context.Context, conn domain.RunnerConnection, capabilitiesJSON *string) error
	MarkRunnerConnectionDisconnected(ctx context.Context, connectionID string, at time.Time, reason string) error
}

// AuditRepoFor opens an AuditRepo bound to one org. The closer is invoked even
// on error.
type AuditRepoFor interface {
	Open(ctx context.Context, orgID string) (AuditRepo, func(), error)
}

// ConnectionRegistry is the live runner WS registry and the stats readers it
// co-locates (core.SystemStatsReader, core.ServiceStatusReader, the
// dispatchmgmt/runnermgmt live readers). It is shared by all three modules:
// Hub is the only writer, API and Scheduler read, so the composition root
// builds exactly one and injects it into all three apps. Live system stats and
// service statuses stay here, never in the org DB, so a heartbeat or a status
// report is never a DB write.
//
// The live view is a set of in-memory maps with TTL self-pruning (lazy expiry on
// read). The audit-DB write and the events.runner.* / events.service.status
// publishes are part of implementing the port, not module logic.
// Loss-on-restart is benign: daemons reconnect and repopulate.
type ConnectionRegistry struct {
	mu        sync.Mutex
	conns     map[string]map[string]*connRecord // {orgID|runnerID} → connID → record
	svcStatus map[string]map[string]svcRecord   // {orgID|runnerID|taskID} -> daemon key

	publisher core.EventPublisher
	repo      AuditRepoFor
	ttl       time.Duration
	now       clock
	logger    *slog.Logger
}

type connRecord struct {
	conn      domain.RunnerConnection
	expiresAt time.Time
	// stats is the connection's latest system snapshot, nil until its first
	// ping carrying one. It goes away with the connection.
	stats *domain.SystemStats
}

// svcRecord is one daemon's snapshot of a service. It lives as long as the
// connection it was reported over: the daemon resends its services' status
// after every welcome.
type svcRecord struct {
	status domain.ServiceStatus
	connID string
}

var (
	_ core.LiveMachineLister   = (*ConnectionRegistry)(nil)
	_ core.SystemStatsReader   = (*ConnectionRegistry)(nil)
	_ core.ServiceStatusReader = (*ConnectionRegistry)(nil)
	_ core.FleetReader         = (*ConnectionRegistry)(nil)
)

// ConnRegistryDeps groups the ConnectionRegistry constructor arguments.
type ConnRegistryDeps struct {
	Publisher core.EventPublisher // nil disables wake/SSE events
	Repo      AuditRepoFor        // nil disables audit-row writes
	TTL       time.Duration       // ≤0 → connDefaultTTL
	Now       clock               // nil → time.Now
	Logger    *slog.Logger
}

// NewConnectionRegistry builds the shared registry.
func NewConnectionRegistry(d ConnRegistryDeps) *ConnectionRegistry {
	logger := d.Logger
	if logger == nil {
		logger = slog.Default()
	}
	ttl := d.TTL
	if ttl <= 0 {
		ttl = connDefaultTTL
	}
	return &ConnectionRegistry{
		conns:     map[string]map[string]*connRecord{},
		svcStatus: map[string]map[string]svcRecord{},
		publisher: d.Publisher,
		repo:      d.Repo,
		ttl:       ttl,
		now:       orNow(d.Now),
		logger:    logger,
	}
}

func runnerKey(orgID, runnerID string) string { return orgID + "|" + runnerID }

// Register stores the live record, writes the audit row, and best-effort
// publishes events.runner.*.connected.
func (r *ConnectionRegistry) Register(ctx context.Context, conn domain.RunnerConnection) error {
	if conn.OrgID == "" {
		return fmt.Errorf("memstate: register: empty orgId on connection %q", conn.ID)
	}
	if conn.RunnerID == "" {
		return fmt.Errorf("memstate: register: empty runnerId on connection %q", conn.ID)
	}
	capsJSON, err := msg.EncodeCapabilities(conn.Capabilities)
	if err != nil {
		return fmt.Errorf("memstate: register: encode capabilities: %w", err)
	}

	rk := runnerKey(conn.OrgID, conn.RunnerID)
	r.mu.Lock()
	m := r.conns[rk]
	if m == nil {
		m = map[string]*connRecord{}
		r.conns[rk] = m
	}
	m[conn.ID] = &connRecord{conn: conn, expiresAt: r.now().Add(r.ttl)}
	r.mu.Unlock()

	if r.repo != nil {
		repo, closeFn, openErr := r.repo.Open(ctx, conn.OrgID)
		if openErr != nil {
			r.logger.Warn("memstate: open audit db", "orgId", conn.OrgID, "err", openErr)
		} else {
			if err := repo.InsertRunnerConnection(ctx, conn, capsJSON); err != nil {
				r.logger.Warn("memstate: insert audit row", "orgId", conn.OrgID, "connId", conn.ID, "err", err)
			}
			closeFn()
		}
	}

	if r.publisher != nil {
		_ = r.publisher.Publish(ctx, msg.TopicRunnerConnected(conn.OrgID, conn.RunnerID), msg.NewRunnerConnectedEvent(conn))
	}
	return nil
}

// Heartbeat stores conn (the hub's current view, which carries what an
// agent:update changed) as the live record, refreshes its TTL and bumps
// lastHeartbeat. A record that expired is re-created. No DB write.
func (r *ConnectionRegistry) Heartbeat(_ context.Context, conn domain.RunnerConnection) error {
	if conn.OrgID == "" || conn.RunnerID == "" {
		return nil
	}
	now := r.now()
	conn.LastHeartbeat = now.UTC()
	rk := runnerKey(conn.OrgID, conn.RunnerID)
	r.mu.Lock()
	defer r.mu.Unlock()
	m := r.conns[rk]
	if m == nil {
		m = map[string]*connRecord{}
		r.conns[rk] = m
	}
	rec := m[conn.ID]
	if rec == nil {
		rec = &connRecord{}
		m[conn.ID] = rec
	}
	rec.conn, rec.expiresAt = conn, now.Add(r.ttl)
	return nil
}

// Unregister removes the live record, stamps the audit row, and publishes
// events.runner.*.disconnected.
func (r *ConnectionRegistry) Unregister(ctx context.Context, orgID, runnerID, connectionID, reason string) error {
	rk := runnerKey(orgID, runnerID)
	r.mu.Lock()
	if m := r.conns[rk]; m != nil {
		delete(m, connectionID)
		if len(m) == 0 {
			delete(r.conns, rk)
		}
	}
	r.dropServiceStatus(orgID, runnerID, connectionID)
	r.mu.Unlock()

	now := r.now().UTC()
	if r.repo != nil {
		repo, closeFn, err := r.repo.Open(ctx, orgID)
		if err != nil {
			r.logger.Warn("memstate: open audit db on unregister", "orgId", orgID, "err", err)
		} else {
			if err := repo.MarkRunnerConnectionDisconnected(ctx, connectionID, now, reason); err != nil {
				r.logger.Warn("memstate: mark disconnected", "orgId", orgID, "connId", connectionID, "err", err)
			}
			closeFn()
		}
	}

	if r.publisher != nil {
		_ = r.publisher.Publish(ctx, msg.TopicRunnerDisconnected(orgID, runnerID), msg.RunnerDisconnectedEvent{
			OrgID:          orgID,
			RunnerID:       runnerID,
			ConnectionID:   connectionID,
			DisconnectedAt: now,
			Reason:         reason,
		})
	}
	return nil
}

// Get returns one connection by id, ok=false when absent or TTL'd out.
func (r *ConnectionRegistry) Get(_ context.Context, orgID, runnerID, connectionID string) (domain.RunnerConnection, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if rec := r.record(orgID, runnerID, connectionID); rec != nil {
		return rec.conn, true, nil
	}
	return domain.RunnerConnection{}, false, nil
}

// ListForOrg returns every live connection for a runner, skipping TTL'd-out
// records.
func (r *ConnectionRegistry) ListForOrg(_ context.Context, orgID, runnerID string) ([]domain.RunnerConnection, error) {
	rk := runnerKey(orgID, runnerID)
	r.mu.Lock()
	defer r.mu.Unlock()
	m := r.conns[rk]
	if len(m) == 0 {
		return nil, nil
	}
	now := r.now()
	out := make([]domain.RunnerConnection, 0, len(m))
	for id, rec := range m {
		if now.After(rec.expiresAt) {
			delete(m, id)
			continue
		}
		out = append(out, rec.conn)
	}
	if len(m) == 0 {
		delete(r.conns, rk)
	}
	return out, nil
}

// SetSystemStats records the latest snapshot of the connection it names
// (stats.ConnectionID), dropped when that connection isn't live. ReportedAt is
// stamped from the registry clock.
func (r *ConnectionRegistry) SetSystemStats(_ context.Context, orgID, runnerID string, stats domain.SystemStats) error {
	stats.ReportedAt = r.now().UTC()
	r.mu.Lock()
	defer r.mu.Unlock()
	if rec := r.record(orgID, runnerID, stats.ConnectionID); rec != nil {
		rec.stats = &stats
	}
	return nil
}

// ListSystemStats returns the latest snapshot of each live connection of the
// runner that reported one within the TTL, newest connection first.
func (r *ConnectionRegistry) ListSystemStats(_ context.Context, orgID, runnerID string) ([]domain.SystemStats, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	var recs []*connRecord
	for id := range r.conns[runnerKey(orgID, runnerID)] {
		if rec := r.record(orgID, runnerID, id); rec != nil && rec.stats != nil && !now.After(rec.stats.ReportedAt.Add(r.ttl)) {
			recs = append(recs, rec)
		}
	}
	slices.SortFunc(recs, func(a, b *connRecord) int {
		return domain.NewestConnectionFirst(a.conn.ConnectedAt, a.conn.ID, b.conn.ConnectedAt, b.conn.ID)
	})
	out := make([]domain.SystemStats, 0, len(recs))
	for _, rec := range recs {
		st := *rec.stats
		if rec.conn.Fingerprint != nil {
			st.Fingerprint = *rec.conn.Fingerprint
		}
		out = append(out, st)
	}
	return out, nil
}

// record returns the (non-expired) record for one connection, pruning it if
// TTL'd out. Caller holds the mutex.
func (r *ConnectionRegistry) record(orgID, runnerID, connectionID string) *connRecord {
	m := r.conns[runnerKey(orgID, runnerID)]
	if m == nil {
		return nil
	}
	rec := m[connectionID]
	if rec == nil {
		return nil
	}
	if r.now().After(rec.expiresAt) {
		delete(m, connectionID)
		return nil
	}
	return rec
}

// LiveMachines lists the daemons connected right now across every org, one
// entry per connection: core.LiveMachineKey of its fingerprint, or of its id
// when it sent none. Duplicate fingerprints stay: cloned machines share the one baked into their
// image and must each count. A daemon reconnecting before its old socket is
// reaped counts twice for those few seconds, which the hourly p95 absorbs.
func (r *ConnectionRegistry) LiveMachines() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	var out []string
	for _, m := range r.conns {
		for id, rec := range m {
			if now.After(rec.expiresAt) {
				continue
			}
			instance := id
			if fp := rec.conn.Fingerprint; fp != nil && *fp != "" {
				instance = *fp
			}
			out = append(out, core.LiveMachineKey(rec.conn.OrgID, rec.conn.RunnerID, instance))
		}
	}
	return out
}
