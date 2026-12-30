package schedulerapp

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/services/scheduler/orgrepos"
	"github.com/runwisp/station-backend/internal/services/scheduler/terminalize"
	"github.com/runwisp/station-backend/internal/services/scheduler/worker"
)

// unseenConnections reconciles, for one org, the connections this process
// never saw: an earlier process had them, so no disconnect event of theirs
// will ever reach afterDisconnectGrace. The worker runs it once per org,
// when the org's disconnect grace (counted from its first cycle) is over, so
// daemons get the same chance to reconnect, and take their executions along,
// as after a dropped socket (worker.Deps.SweepUnseenConnections).
type unseenConnections struct {
	repos *orgrepos.Factory
	reg   *memstate.ConnectionRegistry
	term  *terminalize.Terminalizer
	rn    *runnerNotifier
	grace time.Duration
	clock timex.Clock
	log   *slog.Logger
	// started is when this process began taking connections: one made since
	// is its own.
	started time.Time
}

// sweep closes the org's connections made before firstCycle that are still
// open, or closed but still own active executions (ListOpenRunnerConnections),
// stamping open ones at firstCycle, and runs the post-grace disconnect body for
// each, which also raises runner.offline for a runner that has not come back.
// A connection live in the registry is left alone: its daemon is connected,
// and adoption already moved its rows. So is one this process had that was
// still up at firstCycle: its disconnect event gives it its own full grace,
// which may only have begun a moment ago. With no grace there is no "still
// offline" signal, so rows are only crashed. Then alertClosed covers runners
// whose last connection closed cleanly but whose grace a restart cut short.
func (u *unseenConnections) sweep(ctx context.Context, orgID string, firstCycle time.Time) error {
	bundle, closeFn, err := u.repos.Open(ctx, orgID)
	if err != nil {
		return fmt.Errorf("open org db: %w", err)
	}
	defer closeFn()
	conns, err := bundle.Connections.ListOpenRunnerConnections(ctx, firstCycle)
	if err != nil {
		return fmt.Errorf("list connections: %w", err)
	}
	for _, c := range conns {
		if _, live := u.reg.Get(orgID, c.RunnerID, c.ID); live {
			continue
		}
		// Rows still open count too: Unregister leaves the registry before it
		// stamps the row, and the list above may predate the disconnect.
		if !c.ConnectedAt.Before(u.started) && (c.DisconnectedAt == nil || !c.DisconnectedAt.Before(firstCycle)) {
			continue
		}
		ev := msg.RunnerDisconnectedEvent{
			OrgID:          orgID,
			RunnerID:       c.RunnerID,
			ConnectionID:   c.ID,
			DisconnectedAt: firstCycle,
			Reason:         "unseen",
		}
		if c.DisconnectedAt != nil {
			ev.DisconnectedAt = *c.DisconnectedAt
		} else if err := bundle.Connections.MarkRunnerConnectionDisconnected(ctx, c.ID, firstCycle, ""); err != nil {
			u.log.Warn("unseen connections: close connection", "orgId", orgID, "connId", c.ID, "err", err)
		}
		if u.grace > 0 {
			afterDisconnectGrace(ctx, u.repos, u.reg, u.term, u.rn, u.log, ev)
		} else {
			handleRunnerDisconnected(ctx, u.repos, u.term, u.log, ev)
		}
	}
	if u.grace <= 0 {
		return nil
	}
	return u.alertClosed(ctx, bundle.Connections, orgID, firstCycle)
}

// unalertedLookback bounds how far back alertClosed looks for a disconnect
// that a restart may have kept from alerting.
// ponytail: the inbox row is the only durable "already alerted" record, so an
// org that routes runner.offline only to outbound channels is alerted again on
// each restart for a runner gone less than this; a per-connection alerted_at
// column would close that gap.
const unalertedLookback = 24 * time.Hour

// alertClosed raises runner.offline for runners whose last connection closed
// before firstCycle and that have not come back: a restart inside the
// disconnect grace dropped the timer that would have alerted. A runner whose
// alert is already in the inbox is skipped, so a restart does not repeat it.
func (u *unseenConnections) alertClosed(ctx context.Context, conns worker.RunnerConnectionRepo, orgID string, firstCycle time.Time) error {
	closed, err := conns.ListUnalertedClosedRunnerConnections(ctx, firstCycle.Add(-unalertedLookback), firstCycle)
	if err != nil {
		return fmt.Errorf("list closed connections: %w", err)
	}
	for _, c := range closed {
		afterDisconnectGrace(ctx, u.repos, u.reg, u.term, u.rn, u.log, msg.RunnerDisconnectedEvent{
			OrgID: orgID, RunnerID: c.RunnerID, ConnectionID: c.ID, DisconnectedAt: *c.DisconnectedAt, Reason: "unseen",
		})
	}
	return nil
}
