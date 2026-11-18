package sse

import (
	"log/slog"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/msg"
)

// InboxBroker fans live NotificationInboxEvent messages out to per-org viewer
// channels. The API module opens one wildcard best-effort subscription
// at startup and demultiplexes by orgID: dashboard viewers come and go without
// re-subscribing on the wire.
//
// Lost frames are tolerable: the persisted record is the per-org notifications
// table. A dropped push just means the inbox/badge refreshes on the viewer's
// next poll or reload.
type InboxBroker = EventBroker[msg.NotificationInboxEvent]

// NewInboxBroker wires an InboxBroker. Call Start to open the subscription:
// the constructor does not subscribe so callers can register the dependency
// before the bus is reachable.
func NewInboxBroker(bus core.Subscriber, logger *slog.Logger) *InboxBroker {
	return newEventBroker(bus, logger, "inbox broker", 16,
		msg.TopicNotificationInboxAll,
		func(ev msg.NotificationInboxEvent) string { return ev.OrgID },
	)
}
