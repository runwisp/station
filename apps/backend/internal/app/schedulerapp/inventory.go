package schedulerapp

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/services/scheduler/orgrepos"
	"github.com/runwisp/station-backend/internal/services/scheduler/terminalize"
	"github.com/runwisp/station-backend/internal/services/scheduler/worker"
)

// handleRunnerInventory crashes the executions a reconnected daemon no longer
// owns. The daemon lists every execution it still has in the hello that opens
// a connection (hello.executions); an active row on that connection that
// the daemon acknowledged before connecting and did not list was lost, e.g.
// by a daemon restart without its state. Without this it would stay running
// until its deadline.
//
// Rows not acknowledged yet are kept (a dispatch may still be in flight and
// the ack deadline covers it), and so are rows acknowledged on this
// connection (dispatched after the inventory was sent). Returns true when a
// row was crashed.
func handleRunnerInventory(ctx context.Context, repos *orgrepos.Factory, reg core.LiveConnectionLister, term *terminalize.Terminalizer, clock timex.Clock, logger *slog.Logger, ev msg.RunnerInventoryEvent) bool {
	if ev.OrgID == "" || ev.RunnerID == "" || ev.ConnectionID == "" {
		return false
	}
	conns, err := reg.ListForOrg(ctx, ev.OrgID, ev.RunnerID)
	if err != nil {
		logger.Warn("inventory: list connections", "orgId", ev.OrgID, "runnerId", ev.RunnerID, "err", err)
		return false
	}
	i := slices.IndexFunc(conns, func(c domain.RunnerConnection) bool { return c.ID == ev.ConnectionID })
	if i < 0 {
		return false // already gone: the disconnect reconcile owns its rows
	}
	conn := conns[i]

	bundle, closeFn, err := repos.Open(ctx, ev.OrgID)
	if err != nil {
		logger.Warn("inventory: open org db", "orgId", ev.OrgID, "err", err)
		return false
	}
	defer closeFn()

	// The connected event normally adopted the daemon's rows already; adopting
	// again is a no-op then, and covers the inventory arriving first.
	adoptExecutions(ctx, bundle.Executions, reg, clock.Now(), logger, msg.NewRunnerConnectedEvent(conn))

	// ponytail: one page only; a lost run past it stays active until this
	// connection's disconnect reconcile (which pages through everything).
	// Keyset paging here if daemons with hundreds of runs show up.
	active, err := bundle.Executions.ListActiveByConnection(ctx, ev.RunnerID, ev.ConnectionID, maxDisconnectReap)
	if err != nil {
		logger.Warn("inventory: list active", "orgId", ev.OrgID, "connId", ev.ConnectionID, "err", err)
		return false
	}
	resumed := reconcileListed(ctx, bundle, term, logger, ev)
	lost := slices.DeleteFunc(active, func(e domain.Execution) bool {
		return e.DaemonAckedAt == nil || !e.DaemonAckedAt.Before(conn.ConnectedAt) ||
			slices.Contains(ev.ExecutionIDs, e.ID)
	})
	crashed := crashExecutions(ctx, bundle, term, logger, ev.OrgID, lost,
		domain.EventDetail("connectionId", ev.ConnectionID, "reason", "missing-from-inventory"))
	return crashed || resumed
}

