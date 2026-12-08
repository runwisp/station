package runnermgmt

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/pagecursor"
)

// ListLiveConnections returns the currently-open WS connections for runnerID
// straight from the live registry: no DB read. This is the freshness source for the
// dashboard ("Connected" / "last seen Xs ago"): a stale audit row in the DB
// never lies about liveness here. Returns empty when no live registry is
// wired or the runner has no open sockets.
func (s *Service) ListLiveConnections(ctx context.Context, orgID, runnerID string) ([]domain.RunnerConnection, error) {
	if s.live == nil {
		return nil, nil
	}
	conns, err := s.live.ListForOrg(ctx, orgID, runnerID)
	if err != nil {
		return nil, fmt.Errorf("runnermgmt: list live connections: %w", err)
	}
	return conns, nil
}

// ListSystemStats returns the latest heartbeat-reported system snapshot
// (CPU/memory/identity) of each of the runner's live daemons, newest connection
// first, straight from the live registry: no DB read. Empty means no snapshot
// is available: the runner is offline (snapshots go with their connection),
// its daemons never reported one (old daemons), or no reader is wired. The
// runner is verified to exist first so a bogus id is a clean not-found rather
// than an empty list.
func (s *Service) ListSystemStats(ctx context.Context, orgID, runnerID string) ([]domain.SystemStats, error) {
	if _, err := s.GetRunner(ctx, orgID, runnerID); err != nil {
		return nil, err
	}
	if s.systemStats == nil {
		return nil, nil
	}
	stats, err := s.systemStats.ListSystemStats(ctx, orgID, runnerID)
	if err != nil {
		return nil, fmt.Errorf("runnermgmt: list system stats: %w", err)
	}
	return stats, nil
}

// NewestSystemStats returns, per runner, the latest snapshot of its newest
// live connection that reported one, for the runners list. Runners without
// one are absent. Reads only the live registry, so the caller passes runner
// ids it already read.
func (s *Service) NewestSystemStats(ctx context.Context, orgID string, runnerIDs []string) (map[string]domain.SystemStats, error) {
	out := make(map[string]domain.SystemStats)
	if s.systemStats == nil {
		return out, nil
	}
	for _, id := range runnerIDs {
		stats, err := s.systemStats.ListSystemStats(ctx, orgID, id)
		if err != nil {
			return nil, fmt.Errorf("runnermgmt: newest system stats: %w", err)
		}
		if len(stats) > 0 {
			out[id] = stats[0]
		}
	}
	return out, nil
}

// staleConnectionGrace is how old an open audit row must be before
// reconciliation may stamp it disconnected. Generously above the hub's
// 90s live-record TTL so a connection mid-registration (audit row written,
// live-registry read raced) is never stamped while genuinely alive.
const staleConnectionGrace = 5 * time.Minute

// ListConnections reads one page of runnerID's connection audit rows,
// newest first (openOnly: the open ones); total is set on the first page
// only. The live state of open WS connections lives in the live registry;
// this method covers only the persisted audit.
//
// Open rows are reconciled against the live registry on the way out: a row
// whose disconnected_at is null but whose connection is gone from the registry is
// an orphan: the station stopped (crash, SIGKILL, hot-reload) before the deferred
// Unregister could stamp it. Stamping lazily at read time keeps the audit
// truthful without a DB polling loop.
func (s *Service) ListConnections(ctx context.Context, orgID, runnerID string, openOnly bool, after *domain.RunnerPageKey, limit int) (conns []domain.RunnerConnection, more bool, total *int, err error) {
	err = s.withRepo(ctx, orgID, func(repo Repo) error {
		if err := requireRunnerExists(ctx, repo, runnerID); err != nil {
			return err
		}
		var err error
		conns, more, total, err = pagecursor.Read(limit, after == nil,
			func(limit int) ([]domain.RunnerConnection, error) {
				return repo.ListRunnerConnectionPage(ctx, runnerID, openOnly, after, limit)
			},
			func(limit int) (int, error) { return repo.CountRunnerConnections(ctx, runnerID, openOnly, limit) })
		if err != nil {
			return err
		}
		// Attach the in-flight count per connection so the overview can show
		// what each node is running (cluster) / the host's live load, without a
		// second DB round trip.
		active, err := repo.CountActiveByConnection(ctx, runnerID)
		if err != nil {
			return err
		}
		for i := range conns {
			conns[i].RunningExecutions = active[conns[i].ID]
		}
		conns = s.reconcileOrphans(ctx, repo, orgID, runnerID, conns)
		return nil
	})
	if err != nil && !errors.Is(err, ErrRunnerNotFound) {
		err = fmt.Errorf("runnermgmt: list connections: %w", err)
	}
	return conns, more, total, err
}

// reconcileOrphans stamps disconnected_at on audit rows that claim to be
// open but have no live registry record. Best-effort: any error leaves the
// rows as-is: the next list retries.
func (s *Service) reconcileOrphans(ctx context.Context, repo Repo, orgID, runnerID string, conns []domain.RunnerConnection) []domain.RunnerConnection {
	if s.live == nil {
		return conns
	}
	now := s.clock.Now().UTC()
	cutoff := now.Add(-staleConnectionGrace)
	candidates := false
	for _, c := range conns {
		if c.DisconnectedAt == nil && c.ConnectedAt.Before(cutoff) {
			candidates = true
			break
		}
	}
	if !candidates {
		return conns
	}

	liveConns, err := s.live.ListForOrg(ctx, orgID, runnerID)
	if err != nil {
		return conns
	}
	liveIDs := make(map[string]struct{}, len(liveConns))
	for _, c := range liveConns {
		liveIDs[c.ID] = struct{}{}
	}

	for i := range conns {
		c := &conns[i]
		if c.DisconnectedAt != nil || !c.ConnectedAt.Before(cutoff) {
			continue
		}
		if _, ok := liveIDs[c.ID]; ok {
			continue
		}
		// True disconnect time is unknowable (the station stopped with it); now is
		// the closest honest stamp.
		if err := repo.MarkRunnerConnectionDisconnected(ctx, c.ID, now, ""); err != nil {
			continue
		}
		at := now
		c.DisconnectedAt = &at
	}
	return conns
}
