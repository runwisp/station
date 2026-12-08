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
// operator has stopped. On the hello's inventory event it also removes the
// station-declared services the daemon still holds and the station deleted.
//
// The runner events are queued (events.runner.>), not best-effort: under a
// fleet-wide reconnect a dropped .connected would leave that daemon's
// services down until its next reconnect. A failed pass is redelivered.
package servicereconcile

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/wire"
)

// Reapplier is the narrow taskmgmt surface the consumer needs.
type Reapplier interface {
	ReapplyServices(ctx context.Context, orgID, runnerID, connID string) error
	RemoveDroppedServices(ctx context.Context, orgID, runnerID, connID string, held []string) error
}

// Consumer drains events.runner.> and re-applies services on connect.
type Consumer struct {
	consumers core.QueueConsumerFactory
	reapplier Reapplier
	logger    *slog.Logger
}

// New builds a Consumer.
func New(consumers core.QueueConsumerFactory, reapplier Reapplier, logger *slog.Logger) *Consumer {
	if logger == nil {
		logger = slog.Default()
	}
	return &Consumer{consumers: consumers, reapplier: reapplier, logger: logger}
}

// Run drains the runner events until ctx is cancelled.
func (c *Consumer) Run(ctx context.Context) error {
	q, err := c.consumers.NewQueueConsumer(ctx, core.QueueConsumerConfig{
		Consumer: msg.ConsumerServiceReconcile, FilterTopic: msg.TopicFilterEventsRunner,
		Batch: 8, MaxDeliver: 5, AckWait: 5 * time.Second,
	})
	if err != nil {
		return fmt.Errorf("servicereconcile: consume events.runner: %w", err)
	}
	c.logger.Info("servicereconcile: consumer started", "consumer", msg.ConsumerServiceReconcile)
	err = q.Run(ctx, func(ctx context.Context, m core.InboundMessage) error { return c.handle(ctx, m) })
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

// handle re-applies services on a .connected or .env_changed event and
// removes dropped ones on an .inventory event. The events.runner.> filter also carries other
// runner events, which are acked and ignored: there is nothing to re-assert
// when a runner goes away. An error redelivers the event.
func (c *Consumer) handle(ctx context.Context, m core.InboundMessage) error {
	switch {
	case strings.HasSuffix(m.Topic, ".inventory"):
		var ev msg.RunnerInventoryEvent
		if err := wire.Decode(m.Data, &ev); err != nil {
			c.logger.Warn("servicereconcile: decode runner.inventory", "topic", m.Topic, "err", err)
			return nil
		}
		if err := c.reapplier.RemoveDroppedServices(ctx, ev.OrgID, ev.RunnerID, ev.ConnectionID, ev.Services); err != nil {
			c.logger.Warn("servicereconcile: remove dropped services failed", "orgId", ev.OrgID, "runnerId", ev.RunnerID, "err", err)
			return err
		}
	case strings.HasSuffix(m.Topic, ".env_changed"):
		// The runner's variables changed: every daemon of it re-applies its
		// services with the new env.
		var ev msg.RunnerEnvChangedEvent
		if err := wire.Decode(m.Data, &ev); err != nil {
			c.logger.Warn("servicereconcile: decode runner.env_changed", "topic", m.Topic, "err", err)
			return nil
		}
		if err := c.reapplier.ReapplyServices(ctx, ev.OrgID, ev.RunnerID, ""); err != nil {
			c.logger.Warn("servicereconcile: reapply services failed", "orgId", ev.OrgID, "runnerId", ev.RunnerID, "err", err)
			return err
		}
	case strings.HasSuffix(m.Topic, ".connected"):
		var ev msg.RunnerConnectedEvent
		if err := wire.Decode(m.Data, &ev); err != nil {
			c.logger.Warn("servicereconcile: decode runner.connected", "topic", m.Topic, "err", err)
			return nil
		}
		if err := c.reapplier.ReapplyServices(ctx, ev.OrgID, ev.RunnerID, ev.ConnectionID); err != nil {
			c.logger.Warn("servicereconcile: reapply services failed", "orgId", ev.OrgID, "runnerId", ev.RunnerID, "err", err)
			return err
		}
	}
	return nil
}
