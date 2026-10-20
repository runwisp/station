package schedulerapp

import (
	"context"
	"log/slog"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/services/scheduler/orgrepos"
	"github.com/runwisp/station-backend/internal/services/scheduler/terminalize"
	"github.com/runwisp/station-backend/internal/services/scheduler/worker"
)

// maxDisconnectReap is the page size for reconciling a connection's
// in-flight executions. A runner without a concurrency limit can have more
// on one connection, so the disconnect reconcile pages through them all.
const maxDisconnectReap = 256

// reconcileDisconnect waits out the grace window and then runs
// afterDisconnectGrace. A daemon keeps running its tasks across reconnects and
// its new connection adopts them (handleRunnerConnected), so by then the dead
// connection owns only the runs of a daemon that did not come back. Crashing
// on socket loss instead would turn every daemon reconnect and network blip
// into false "crashed" rows (and drop the daemon's real terminal when it later
// arrives, since it loses the guarded-UPDATE race). With grace == 0 there is no
// wait, so no safe "still offline" signal: the rows are crashed, no alert.
func reconcileDisconnect(ctx context.Context, repos *orgrepos.Factory, reg *memstate.ConnectionRegistry, term *terminalize.Terminalizer, grace time.Duration, rn *runnerNotifier, clock timex.Clock, logger *slog.Logger, ev msg.RunnerDisconnectedEvent) bool {
	if ev.OrgID == "" || ev.ConnectionID == "" {
		return false
	}
	if grace <= 0 {
		return handleRunnerDisconnected(ctx, repos, term, logger, ev)
	}
	timer := clock.NewTimer(grace)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C():
	}
	return afterDisconnectGrace(ctx, repos, reg, term, rn, logger, ev)
}

// afterDisconnectGrace runs once a connection has been gone for the grace:
// it raises runner.offline (rn, nil-safe) when no connection of the runner is
// live, then crashes whatever the dead connection still owns, even while other
// connections of the runner are live: they are other daemons, and this one's
// runs would have moved to its new connection had it come back.
func afterDisconnectGrace(ctx context.Context, repos *orgrepos.Factory, reg *memstate.ConnectionRegistry, term *terminalize.Terminalizer, rn *runnerNotifier, logger *slog.Logger, ev msg.RunnerDisconnectedEvent) bool {
	conns, err := reg.ListForOrg(ctx, ev.OrgID, ev.RunnerID)
	switch {
	case err != nil:
		// Don't alert off a transient registry hiccup.
		logger.Warn("disconnect: registry list, skipping offline alert",
			"orgId", ev.OrgID, "runnerId", ev.RunnerID, "err", err)
	case ev.Reason == msg.DisconnectReasonRunnerDeleted || ev.Reason == msg.DisconnectReasonOrgDeleted:
		// Gone on purpose: nothing is offline to alert about.
	case len(conns) == 0:
		rn.offline(ctx, ev)
	}
	return handleRunnerDisconnected(ctx, repos, term, logger, ev)
}

// handleRunnerDisconnected terminalizes every execution still owned by the
// dead connection as crashed/connection-lost: the run state on the daemon
// is unknown once its socket is gone. Late daemon updates for these rows
// lose the guarded-UPDATE race and are dropped. Returns true when at least
// one row was reconciled (so the caller wakes the org for retries).
func handleRunnerDisconnected(ctx context.Context, repos *orgrepos.Factory, term *terminalize.Terminalizer, logger *slog.Logger, ev msg.RunnerDisconnectedEvent) bool {
	if ev.OrgID == "" || ev.ConnectionID == "" {
		return false
	}
	bundle, closeFn, err := repos.Open(ctx, ev.OrgID)
	if err != nil {
		logger.Warn("disconnect: open org db", "orgId", ev.OrgID, "err", err)
		return false
	}
	defer closeFn()

	// Page until the connection owns nothing active: nothing else ends a run
	// without a timeout. A page that moves nothing (every row lost its race
	// or failed) ends the loop instead of spinning on the same rows.
	detail := domain.EventDetail("connectionId", ev.ConnectionID, "reason", ev.Reason)
	reconciled := false
	for {
		active, err := bundle.Executions.ListActiveByConnection(ctx, ev.RunnerID, ev.ConnectionID, maxDisconnectReap)
		if err != nil {
			logger.Warn("disconnect: list active", "orgId", ev.OrgID, "connId", ev.ConnectionID, "err", err)
			return reconciled
		}
		moved := crashExecutions(ctx, bundle, term, logger, ev.OrgID, active, detail)
		reconciled = reconciled || moved
		if len(active) < maxDisconnectReap || !moved {
			return reconciled
		}
	}
}

