// Package servicereconcile is the API-side consumer that re-declares an org's
// always-on services whenever their runner reconnects. A daemon that restarted
// while offline loses its in-memory task registry; on its next WS auth Hub
// publishes events.runner.{org}.{runner}.connected, and this consumer re-applies
// every service task that runner owns so the supervisor picks them up again.
//
// It mirrors the offline-backoff story for executions (the scheduler wakes the
// org on the same event) but lives in the API because services are
// API-declared: the scheduler never touches them. The
// re-apply is autostart=false: a reconnect must never restart a service an
// operator has stopped.
package servicereconcile

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/wire"
)

// QueueGroupReconcile names the consumer's subscriber group, so each runner
// event is handled once.
const QueueGroupReconcile = "api-service-reconcile"

// Reapplier is the narrow taskmgmt surface the consumer needs.
type Reapplier interface {
	ReapplyServices(ctx context.Context, orgID, runnerID, connID string) error
}

// Consumer subscribes to events.runner.> and re-applies services on connect.
type Consumer struct {
	bus       core.Subscriber
	reapplier Reapplier
	logger    *slog.Logger
}

// New builds a Consumer.
func New(bus core.Subscriber, reapplier Reapplier, logger *slog.Logger) *Consumer {
	if logger == nil {
		logger = slog.Default()
	}
	return &Consumer{bus: bus, reapplier: reapplier, logger: logger}
}

// Run installs the grouped subscription and blocks on ctx. Returns when
// ctx is cancelled.
func (c *Consumer) Run(ctx context.Context) error {
	if err := c.bus.Subscribe(ctx, msg.TopicFilterEventsRunner, QueueGroupReconcile, c.handle); err != nil {
		return fmt.Errorf("servicereconcile: subscribe events.runner: %w", err)
	}
	c.logger.Info("servicereconcile: consumer started", "queueGroup", QueueGroupReconcile)
	<-ctx.Done()
	return nil
}

// handle re-applies services on a .connected event. The events.runner.> filter
// also carries .disconnected events, which are ignored: there is nothing to
// re-assert when a runner goes away.
func (c *Consumer) handle(m core.InboundMessage) {
	if !strings.HasSuffix(m.Topic, ".connected") {
		return
	}
	var ev msg.RunnerConnectedEvent
	if err := wire.Decode(m.Data, &ev); err != nil {
		c.logger.Warn("servicereconcile: decode runner.connected", "topic", m.Topic, "err", err)
		return
	}
	if err := c.reapplier.ReapplyServices(context.Background(), ev.OrgID, ev.RunnerID, ev.ConnectionID); err != nil {
		c.logger.Warn("servicereconcile: reapply services failed",
			"orgId", ev.OrgID, "runnerId", ev.RunnerID, "err", err)
	}
}
