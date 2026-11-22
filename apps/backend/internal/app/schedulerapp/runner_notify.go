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
	"github.com/runwisp/station-backend/internal/services/scheduler/notifydelivery"
	"github.com/runwisp/station-backend/internal/services/scheduler/worker"
)

// outageFlagTTL bounds the "offline was notified" flag. It only has to outlive
// an outage; a runner gone longer than this simply gets no paired "online"
// notification when it finally returns.
const outageFlagTTL = 30 * 24 * time.Hour

// runnerNotifier raises runner.offline / runner.online notifications. It holds
// no state of its own: pairing lives in the state outage flag and, for an
// outage older than the flag store, in the connection history (endsOutage), so
// either half can be raised by any handler invocation.
type runnerNotifier struct {
	raise func(ctx context.Context, ev msg.NotificationRaisedEvent)
	// flags holds the per-runner "runner.offline was raised for the current
	// outage" flag. ClaimSent and ClearSent are atomic test-and-set, so of
	// several handlers racing on the same outage exactly one claims (raises
	// offline) and exactly one clears (online).
	flags *memstate.NotifyDedup
	clock timex.Clock
	log   *slog.Logger
}

// offline raises runner.offline for a disconnect the caller has already
// confirmed is still an outage (the grace window passed and the registry shows
// no live connection, for a cluster runner, every node is gone).
// A second disconnect event for the same outage (another cluster node
// finishing its grace at the same instant) loses the atomic claim
// and stays silent.
func (n *runnerNotifier) offline(ctx context.Context, ev msg.RunnerDisconnectedEvent) {
	if n == nil {
		return
	}
	key := notifydelivery.RunnerOfflineKey(ev.OrgID, ev.RunnerID)
	// Claim first: a lost notification beats a notification storm if the
	// publish below is retried by a redelivered disconnect event.
	claimed, err := n.flags.ClaimSent(ctx, key, outageFlagTTL)
	if err != nil {
		n.log.Warn("runner offline: claim flag", "orgId", ev.OrgID, "runnerId", ev.RunnerID, "err", err)
		return
	}
	if !claimed {
		return
	}
	// No detail: the title says it all, and a sentence restating it is noise.
	// No clock time either: the inbox and the email already show when it
	// happened, and a UTC time reads wrong to everyone outside UTC.
	n.raise(ctx, msg.NotificationRaisedEvent{
		OrgID:    ev.OrgID,
		RunnerID: ev.RunnerID,
		Kind:     string(domain.KindRunnerOffline),
	})
}

// online raises runner.online when the connection ends an outage: one an
// offline alert claimed the flag for, or, since the flag store may be younger
// than the outage (a restart), one the caller found in the connection history
// (outage, see endsOutage). Either way the flag is cleared so the next outage
// can alert again. A flap inside the disconnect grace (which never alerted)
// stays silent.
func (n *runnerNotifier) online(ctx context.Context, ev msg.RunnerConnectedEvent, outage bool) {
	if n == nil || ev.OrgID == "" || ev.RunnerID == "" {
		return
	}
	key := notifydelivery.RunnerOfflineKey(ev.OrgID, ev.RunnerID)
	was, err := n.flags.ClearSent(ctx, key)
	if err != nil {
		// The flag may still be set: the next connect retries the pairing.
		n.log.Warn("runner online: clear flag", "orgId", ev.OrgID, "runnerId", ev.RunnerID, "err", err)
	}
	if !was && !outage {
		return
	}
	n.raise(ctx, msg.NotificationRaisedEvent{
		OrgID:    ev.OrgID,
		RunnerID: ev.RunnerID,
		Kind:     string(domain.KindRunnerOnline),
	})
}

// endsOutage reports whether the connection behind ev ends an outage the
// offline alert covered: the grace is on, no other connection of the runner is
// live, and its last disconnect is older than the grace. A runner never seen
// before, or one with a connection row still open (one this process never saw
// and has not reconciled yet, so no offline alert either), is no outage.
func endsOutage(ctx context.Context, history worker.RunnerConnectionRepo, reg core.LiveConnectionLister, grace time.Duration, now time.Time, ev msg.RunnerConnectedEvent) (bool, error) {
	if grace <= 0 {
		return false, nil
	}
	live, err := reg.ListForOrg(ctx, ev.OrgID, ev.RunnerID)
	if err != nil {
		return false, err
	}
	for _, c := range live {
		if c.ID != ev.ConnectionID {
			return false, nil
		}
	}
	rows, err := history.ListRunnerConnectionsByRunnerID(ctx, ev.RunnerID)
	if err != nil {
		return false, err
	}
	var last time.Time
	for _, c := range rows {
		switch {
		case c.ID == ev.ConnectionID:
		case c.DisconnectedAt == nil:
			return false, nil
		case c.DisconnectedAt.After(last):
			last = *c.DisconnectedAt
		}
	}
	return !last.IsZero() && now.Sub(last) >= grace, nil
}
