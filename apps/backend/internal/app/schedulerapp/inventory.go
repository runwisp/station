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

// reconcileListed revises the station's guesses about the runs the daemon
// still owns, which it made while the daemon was away:
//   - crashed/connection-lost: the run never died, so it reads running again
//     (terminalize.Resume). Without this a long-running run (a service) shows
//     lost until it ends, however long the runner has been back.
//   - stopped/abandoned: the stop never reached the daemon (the stop deadline
//     or the disconnect grace lapsed first), so it is sent again. The stop
//     waited on the row, not in memory, for as long as the daemon was gone.
//
// Either way the daemon's terminal report later settles the row (statewriter
// correctLost for the stop). Returns true when a run was resumed (the caller
// wakes the org: a superseded retry or a reclaimed slot changes its plan).
func reconcileListed(ctx context.Context, bundle worker.OrgRepos, term *terminalize.Terminalizer, logger *slog.Logger, ev msg.RunnerInventoryEvent) bool {
	resumed := false
	for i, id := range ev.ExecutionIDs {
		if i == maxDisconnectReap {
			logger.Warn("inventory: too many executions to check for stops", "orgId", ev.OrgID, "connId", ev.ConnectionID, "listed", len(ev.ExecutionIDs))
			return resumed
		}
		exec, err := bundle.Executions.GetExecutionByID(ctx, id)
		if err != nil {
			if !errors.Is(err, core.ErrNotFound) {
				logger.Warn("inventory: load execution", "orgId", ev.OrgID, "executionId", id, "err", err)
			}
			continue
		}
		if exec.RunnerID != ev.RunnerID {
			continue
		}
		if exec.EndedOnDisconnect() {
			ok, err := term.Resume(ctx, bundle.Executions, ev.OrgID, exec, ev.ConnectionID)
			if err != nil {
				logger.Warn("inventory: resume lost run", "orgId", ev.OrgID, "executionId", id, "err", err)
			}
			if ok {
				resumed = true
				logger.Info("inventory: runner reconnected still running a run marked connection-lost; resumed it",
					"orgId", ev.OrgID, "executionId", id, "connId", ev.ConnectionID)
			}
			continue
		}
		if exec.Status != domain.ExecutionStatusStopped || exec.EndReason == nil || *exec.EndReason != domain.EndReasonAbandoned {
			continue
		}
		term.ResendStop(ctx, bundle.Executions, ev.OrgID, exec, ev.ConnectionID, "resent: the runner reconnected still running it")
	}
	return resumed
}

// maxOrgInventories bounds one org's inventory checks in flight, each up to a
// few hundred queries, so a reconnect storm in one org can't hold the shared
// database pool. A hello past it goes unchecked: its lost runs end at the
// connection's disconnect reconcile or their deadline instead.
const maxOrgInventories = 4

// orgSlots counts work in flight per org, up to max each.
type orgSlots struct {
	mu  sync.Mutex
	n   map[string]int
	max int
}

// take claims a slot for org, or reports false when all max are taken.
func (s *orgSlots) take(org string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.n[org] >= s.max {
		return false
	}
	if s.n == nil {
		s.n = map[string]int{}
	}
	s.n[org]++
	return true
}

// give returns a slot taken for org.
func (s *orgSlots) give(org string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.n[org]--; s.n[org] <= 0 {
		delete(s.n, org)
	}
}
