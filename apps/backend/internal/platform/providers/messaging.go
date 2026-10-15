// Package providers turns config into the core port set the modules consume:
// the in-process event bus, the filesystem log-archive store and the Postgres
// databases. A module is handed whichever subset of the core ports it uses and
// never sees the concrete implementation.
package providers

import (
	"log/slog"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/platform/eventbus"
)

// Messaging is the transport-neutral messaging port set a module consumes, plus
// the provider lifecycle hook (Close) main needs. A service is
// handed whichever subset of these ports it uses and never sees the concrete
// driver. The publish ports double as QueuePublisher (the alias type).
type Messaging struct {
	Publisher      core.EventPublisher
	QueuePublisher core.QueuePublisher
	Subscriber     core.Subscriber
	Replier        core.Replier
	Requester      core.Requester
	Consumers      core.QueueConsumerFactory

	// Close releases the bus (defer it in main).
	Close func()
}

// OpenMessaging is the in-process message bus: a best-effort delivery layer
// plus an in-memory work queue.
func OpenMessaging(logger *slog.Logger) (*Messaging, error) {
	mb := eventbus.Open(logger)
	return &Messaging{
		Publisher:      mb.Publisher(),
		QueuePublisher: mb.QueuePublisher(),
		Subscriber:     mb,
		Replier:        mb,
		Requester:      mb,
		Consumers:      mb,
		Close:          mb.Close,
	}, nil
}
