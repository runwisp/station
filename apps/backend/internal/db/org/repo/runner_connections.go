package orgrepo

import (
	"context"
	"time"

	orgsqlc "github.com/runwisp/station-backend/internal/db/org/sqlc"
	"github.com/runwisp/station-backend/internal/domain"
)

// ListRunnerConnectionsByRunnerID returns the newest 50 audit rows for
// runnerID, newest first. Live state (open sockets) is in the live registry;
// this is the historical record only.
func (r *Repo) ListRunnerConnectionsByRunnerID(ctx context.Context, runnerID string) ([]domain.RunnerConnection, error) {
	rows, err := r.q.ListRunnerConnectionsByRunnerID(ctx, orgsqlc.ListRunnerConnectionsByRunnerIDParams{OrgID: r.orgID, RunnerID: runnerID})
	if err != nil {
		return nil, err
	}
	return mapRowsOK(rows, toDomainRunnerConnection), nil
}

// ListOpenRunnerConnections returns the connections opened before `before`
// (the org's first scheduler cycle) that are still open, or closed but still
// own active executions: the ones whose disconnect may never have been
// reconciled.
func (r *Repo) ListOpenRunnerConnections(ctx context.Context, before time.Time) ([]domain.RunnerConnection, error) {
	rows, err := r.q.ListOpenRunnerConnections(ctx, orgsqlc.ListOpenRunnerConnectionsParams{OrgID: r.orgID, Before: timeToEpochMS(before)})
	if err != nil {
		return nil, err
	}
	return mapRowsOK(rows, toDomainRunnerConnection), nil
}

// ListUnalertedClosedRunnerConnections returns each runner's last connection
// when it closed in [since, before), no connection of the runner is open or
// closed later, and no runner.offline inbox row covers the close.
func (r *Repo) ListUnalertedClosedRunnerConnections(ctx context.Context, since, before time.Time) ([]domain.RunnerConnection, error) {
	s, b := timeToEpochMS(since), timeToEpochMS(before)
	rows, err := r.q.ListUnalertedClosedRunnerConnections(ctx, orgsqlc.ListUnalertedClosedRunnerConnectionsParams{OrgID: r.orgID, Since: &s, Before: &b})
	if err != nil {
		return nil, err
	}
	return mapRowsOK(rows, toDomainRunnerConnection), nil
}

// InsertRunnerConnection writes the audit row Hub creates on every successful
// daemon WS auth, then prunes the runner's closed rows past the newest 50. The
// plaintext capabilities are passed pre-marshalled so the repo doesn't need to
// know the JSON shape.
func (r *Repo) InsertRunnerConnection(ctx context.Context, conn domain.RunnerConnection, capabilitiesJSON *string) error {
	err := r.q.InsertRunnerConnection(ctx, orgsqlc.InsertRunnerConnectionParams{
		OrgID:            r.orgID,
		ID:               conn.ID,
		RunnerID:         conn.RunnerID,
		Fingerprint:      conn.Fingerprint,
		AgentVersion:     conn.AgentVersion,
		Ip:               conn.IP,
		Capabilities:     capabilitiesJSON,
		ConcurrencyLimit: nullableIntToInt64(conn.ConcurrencyLimit),
		ConnectedAt:      timeToEpochMS(conn.ConnectedAt),
		LastHeartbeat:    timeToEpochMS(conn.LastHeartbeat),
	})
	if err != nil {
		return err
	}
	// Best-effort: a failed prune is retried by the next connect.
	_ = r.q.PruneRunnerConnections(ctx, orgsqlc.PruneRunnerConnectionsParams{OrgID: r.orgID, RunnerID: conn.RunnerID})
	return nil
}

// MarkRunnerConnectionDisconnected stamps disconnected_at on a connection
// audit row, with the hub's reason for the close (empty when unknown).
func (r *Repo) MarkRunnerConnectionDisconnected(ctx context.Context, connectionID string, at time.Time, reason string) error {
	ms := timeToEpochMS(at)
	return r.q.MarkRunnerConnectionDisconnected(ctx, orgsqlc.MarkRunnerConnectionDisconnectedParams{
		OrgID:          r.orgID,
		ID:             connectionID,
		DisconnectedAt: &ms,
		CloseReason:    reason,
	})
}

func toDomainRunnerConnection(row orgsqlc.RunnerConnection) domain.RunnerConnection {
	return domain.RunnerConnection{
		ID:               row.ID,
		RunnerID:         row.RunnerID,
		Fingerprint:      row.Fingerprint,
		AgentVersion:     row.AgentVersion,
		IP:               row.Ip,
		Capabilities:     nil,
		ConcurrencyLimit: nullableInt64ToInt(row.ConcurrencyLimit),
		ConnectedAt:      epochMSToTime(row.ConnectedAt),
		DisconnectedAt:   nullableEpochMS(row.DisconnectedAt),
		LastHeartbeat:    epochMSToTime(row.LastHeartbeat),
	}
}

// ListRunnerConnectionPage reads up to limit of the runner's connection
// rows, newest first, after the key; openOnly keeps the open ones.
func (r *Repo) ListRunnerConnectionPage(ctx context.Context, runnerID string, openOnly bool, after *domain.RunnerPageKey, limit int) ([]domain.RunnerConnection, error) {
	at, id := pageBound(after)
	rows, err := r.q.ListRunnerConnectionPage(ctx, orgsqlc.ListRunnerConnectionPageParams{
		OrgID: r.orgID, RunnerID: runnerID, OpenOnly: openOnly, AfterAt: at, AfterID: id, Limit: int64(limit),
	})
	if err != nil {
		return nil, err
	}
	return mapRowsOK(rows, toDomainRunnerConnection), nil
}

// CountRunnerConnections counts the runner's connection rows (openOnly: the
// open ones), up to limit.
func (r *Repo) CountRunnerConnections(ctx context.Context, runnerID string, openOnly bool, limit int) (int, error) {
	n, err := r.q.CountRunnerConnections(ctx, orgsqlc.CountRunnerConnectionsParams{
		OrgID: r.orgID, RunnerID: runnerID, OpenOnly: openOnly, Limit: int64(limit),
	})
	return int(n), err
}
