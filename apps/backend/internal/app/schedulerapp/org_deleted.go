package schedulerapp

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/wire"
	"github.com/runwisp/station-backend/internal/services/scheduler/orgpurge"
)

// subscribeOrgDeleted queues a deleted org for its purge, which the worker
// runs at the org's next claim, and nudges the worker to claim it now.
// Fan-out, not grouped: the purger's queue is this process's own.
func subscribeOrgDeleted(ctx context.Context, bus core.Subscriber, purger *orgpurge.Purger, nudge func(), logger *slog.Logger) error {
	if err := bus.Subscribe(ctx, msg.TopicFilterEventsOrgDeleted, "", func(m core.InboundMessage) {
		var ev msg.OrgDeletedEvent
		if err := wire.Decode(m.Data, &ev); err != nil || ev.OrgID == "" {
			logger.Warn("scheduler: bad org deleted event", "err", err)
			return
		}
		purger.Deleted(ctx, ev.OrgID)
		nudge()
	}); err != nil {
		return fmt.Errorf("subscribe org deleted: %w", err)
	}
	return nil
}
