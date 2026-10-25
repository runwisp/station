package sse

import (
	"log/slog"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/msg"
)

// ServiceStatusBroker fans live ServiceStatusEvent messages out to per-org
// viewer channels. One wildcard best-effort subscription,
// demultiplexed by orgID: the handler then filters to the one task a viewer is
// watching. Mirrors InboxBroker; service-status volume is tiny (one frame per
// supervisor change), so org-keying plus a handler-side task filter is simpler
// than a per-task fan-out and stays org-scoped for auth.
//
// Lost frames are tolerable: the persisted-enough record is the registry snapshot
// the GET endpoint serves. A dropped push just means the panel refreshes on the
// viewer's next reload.
type ServiceStatusBroker = EventBroker[msg.ServiceStatusEvent]

// NewServiceStatusBroker wires a broker. Call Start to open the subscription:
// the constructor does not subscribe so callers can register the dependency
// before the bus is reachable.
func NewServiceStatusBroker(bus core.Subscriber, logger *slog.Logger) *ServiceStatusBroker {
	return newEventBroker(bus, logger, "service-status broker", 16,
		msg.TopicServiceStatusAll,
		func(ev msg.ServiceStatusEvent) string { return ev.OrgID },
	)
}
