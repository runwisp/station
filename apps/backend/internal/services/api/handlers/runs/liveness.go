package runshandlers

import (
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
	cache    map[string]bool
}

// NewRunnerLivenessResolver builds a resolver bound to one org. A nil registry
// yields a resolver that always reports unknown (nil): handlers wired without
// a registry (e.g. gen-openapi) degrade gracefully rather than panic.
func NewRunnerLivenessResolver(registry core.LiveConnectionLister, orgID string) *RunnerLivenessResolver {
	return &RunnerLivenessResolver{
		registry: registry,
		orgID:    orgID,
		cache:    map[string]bool{},
	}
}

// Resolve returns the runnerOnline flag for one execution: nil for non-pending
// rows (where the field is meaningless), nil when no registry is wired
// (unknown: the banner falls back), else a pointer to whether the runner
// currently has a live connection.
func (r *RunnerLivenessResolver) Resolve(e domain.Execution) *bool {
	if e.Status != domain.ExecutionStatusPending {
		return nil
	}
	return r.Online(e.RunnerID)
}

// Online reports whether runnerID has a live connection; nil when no
// registry is wired (unknown). Cached per runner.
func (r *RunnerLivenessResolver) Online(runnerID string) *bool {
	if r == nil || r.registry == nil {
		return nil
	}
	online, ok := r.cache[runnerID]
	if !ok {
		online = len(r.registry.ListForOrg(r.orgID, runnerID)) > 0
		r.cache[runnerID] = online
	}
	return &online
}
