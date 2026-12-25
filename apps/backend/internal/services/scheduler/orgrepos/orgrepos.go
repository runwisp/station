// Package orgrepos centralizes the per-org DB opener-to-repo bridging used
// by scheduler. Both worker and statewriter need to open an org DB, build
// the same repo bundle, and close it again.
package orgrepos

import (
	"cmp"
	"context"
	"log/slog"

	"github.com/runwisp/station-backend/internal/core"
	orgrepo "github.com/runwisp/station-backend/internal/db/org/repo"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/metrics"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/services/scheduler/retention"
	"github.com/runwisp/station-backend/internal/services/scheduler/statewriter"
	"github.com/runwisp/station-backend/internal/services/scheduler/terminalize"
	"github.com/runwisp/station-backend/internal/services/scheduler/worker"
)

// Deps groups the cross-cutting dependencies the factory needs to construct
// per-org bundles. Clock/Logger are required to wire the retention.Inserter
// into every bundle (worker + statewriter share it).
type Deps struct {
	Opener  core.OrgDBOpener
	Clock   timex.Clock
	Logger  *slog.Logger
	Metrics *metrics.Registry
	// RetentionRuns is the default keep-N for tasks without their own
	// retention (see retention.New).
	RetentionRuns int
	// QueueFull (optional) raises run.queue_full when a capped insert drops
	// a row (see retention.Inserter.InsertCapped).
	QueueFull *retention.QueueFullAlert
	// Online reports whether a runner can start runs now (see retention.New).
	Online func(orgID, runnerID string) bool
}

// Factory implements worker.RepoFactory and statewriter.RepoFactory by
// wrapping a core.OrgDBOpener.
type Factory struct {
	opener        core.OrgDBOpener
	clock         timex.Clock
	logger        *slog.Logger
	reg           *metrics.Registry
	retentionRuns int
	queueFull     *retention.QueueFullAlert
	online        func(orgID, runnerID string) bool
}

// New wires a Factory around a per-org DB opener and the cross-cutting deps.
// Logger and Clock fall back to slog.Default + timex.System if zero.
func New(d Deps) *Factory {
	logger := cmp.Or(d.Logger, slog.Default())
	clock := cmp.Or(d.Clock, timex.System())
	return &Factory{
		opener:        d.Opener,
		clock:         clock,
		logger:        logger,
		reg:           d.Metrics,
		retentionRuns: d.RetentionRuns,
		queueFull:     d.QueueFull,
		online:        d.Online,
	}
}

// Open returns the bundle of per-org repos the worker uses.
func (f *Factory) Open(ctx context.Context, orgID string) (worker.OrgRepos, func(), error) {
	db, release, err := f.opener.Open(ctx, orgID)
	if err != nil {
		return worker.OrgRepos{}, func() {}, err
	}
	r := orgrepo.New(db, orgID, f.reg)
	return worker.OrgRepos{
		Schedules:   r,
		Tasks:       r,
		Runners:     r,
		Executions:  r,
		Triggers:    r,
		Inserter:    f.inserter(r, orgID),
		Routes:      r,
		Settings:    r,
		Connections: r,
		CheckIns:    orgrepo.InTx[worker.CheckInRepo]{Repo: r},
	}, release, nil
}

// inserter builds the org's retention Inserter. A run its queue cap ends fires
// its triggers like any other skipped run.
func (f *Factory) inserter(r *orgrepo.Repo, orgID string) *retention.Inserter {
	ins := retention.New(r, orgID, f.retentionRuns, f.queueFull, f.online, f.clock, f.logger)
	ins.OnSkipped = func(ctx context.Context, exec domain.Execution) {
		terminalize.ExpandTriggers(ctx, terminalize.PostEffectsDeps{Tasks: r, Triggers: r, Execs: r, Inserter: ins}, f.clock, f.logger, orgID, exec)
	}
	return ins
}

// OpenWriter returns the executions, tasks, triggers repos plus a retention
// Inserter for an org, all bound to a single shared org DB handle so the
// caller closes once. Statewriter's retries, trigger fan-outs and service runs
// apply retention to every row they insert.
func (f *Factory) OpenWriter(ctx context.Context, orgID string) (statewriter.OrgRepos, func(), error) {
	db, release, err := f.opener.Open(ctx, orgID)
	if err != nil {
		return statewriter.OrgRepos{}, func() {}, err
	}
	r := orgrepo.New(db, orgID, f.reg)
	return statewriter.OrgRepos{
		Executions: r,
		Tasks:      r,
		Triggers:   r,
		Inserter:   f.inserter(r, orgID),
	}, release, nil
}

// UsageCounts opens orgID's DB for its runner and task totals (the update check).
func (f *Factory) UsageCounts(ctx context.Context, orgID string) (runners, tasks int64, err error) {
	db, release, err := f.opener.Open(ctx, orgID)
	if err != nil {
		return 0, 0, err
	}
	defer release()
	return orgrepo.New(db, orgID, f.reg).UsageCounts(ctx)
}
