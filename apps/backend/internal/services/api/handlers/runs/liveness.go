package runshandlers

import (
	"context"
	"log/slog"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
)

// RunnerLivenessResolver resolves and caches per-runner liveness for the span
// of a single API response. A list of N executions on one runner costs a
// single registry lookup, not N, and liveness is consulted only for pending
// rows, the sole state where runnerOnline drives the dashboard's "why is this
// pending" banner. Not safe for concurrent use; build one per request.
type RunnerLivenessResolver struct {
	registry core.LiveConnectionLister
	orgID    string
	logger   *slog.Logger
	cache    map[string]bool
}

// NewRunnerLivenessResolver builds a resolver bound to one org. A nil registry
// yields a resolver that always reports unknown (nil): handlers wired without
// a registry (e.g. gen-openapi) degrade gracefully rather than panic.
func NewRunnerLivenessResolver(registry core.LiveConnectionLister, orgID string, logger *slog.Logger) *RunnerLivenessResolver {
	return &RunnerLivenessResolver{
		registry: registry,
		orgID:    orgID,
		logger:   logger,
		cache:    map[string]bool{},
	}
}

// Resolve returns the runnerOnline flag for one execution: nil for non-pending
// rows (where the field is meaningless), nil when no registry is wired or the
// lookup errors (unknown: the banner falls back), else a pointer to whether
// the runner currently has a live connection. The per-runner result is cached
// across the response.
func (r *RunnerLivenessResolver) Resolve(ctx context.Context, e domain.Execution) *bool {
	if e.Status != domain.ExecutionStatusPending {
		return nil
	}
	return r.Online(ctx, e.RunnerID)
}

// Online reports whether runnerID has a live connection; nil when no
// registry is wired or the lookup errors (unknown). Cached per runner.
func (r *RunnerLivenessResolver) Online(ctx context.Context, runnerID string) *bool {
	if r == nil || r.registry == nil {
		return nil
	}
	online, ok := r.cache[runnerID]
	if !ok {
		conns, err := r.registry.ListForOrg(ctx, r.orgID, runnerID)
		if err != nil {
			if r.logger != nil {
				r.logger.Warn("resolve runner liveness",
					"orgId", r.orgID, "runnerId", runnerID, "err", err)
			}
			return nil
		}
		online = len(conns) > 0
		r.cache[runnerID] = online
	}
	return &online
}
