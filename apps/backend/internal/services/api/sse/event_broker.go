package sse

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/platform/wire"
)

// EventBroker fans one inbound event feed out to per-key viewer channels.
// It is the shared implementation behind Broker,
// InboxBroker, and ServiceStatusBroker: they differ only in event type,
// subscribed topic, dispatch key, and buffer size.
type EventBroker[T any] struct {
	bus    core.Subscriber
	logger *slog.Logger
	name   string
	topic  string
	keyOf  func(T) string
	*fanout[T]
}

// newEventBroker wires an EventBroker. Call Start to open the subscription:
// the constructor does not subscribe so callers can register the
// dependency before the bus is reachable.
func newEventBroker[T any](bus core.Subscriber, logger *slog.Logger, name string, bufSize int, topic string, keyOf func(T) string) *EventBroker[T] {
	if logger == nil {
		logger = slog.Default()
	}
	return &EventBroker[T]{
		bus:    bus,
		logger: logger,
		name:   name,
		topic:  topic,
		keyOf:  keyOf,
		fanout: newFanout[T](bufSize),
	}
}

// Start opens the subscription, which stays alive until ctx is cancelled.
func (b *EventBroker[T]) Start(ctx context.Context) error {
	if err := b.bus.Subscribe(ctx, b.topic, "", b.handle); err != nil {
		return fmt.Errorf("sse %s: subscribe %s: %w", b.name, b.topic, err)
	}
	return nil
}

func (b *EventBroker[T]) handle(m core.InboundMessage) {
	var ev T
	if err := wire.Decode(m.Data, &ev); err != nil {
		b.logger.Warn(fmt.Sprintf("sse %s: bad event", b.name), "topic", m.Topic, "err", err)
		return
	}
	key := b.keyOf(ev)
	if key == "" {
		return
	}
	b.dispatch(key, ev)
}

// Subscribe registers a viewer for key. The returned channel is buffered;
// callers must drain promptly (dispatch drops on a full buffer). Call the
// returned cancel func to detach when the viewer leaves.
func (b *EventBroker[T]) Subscribe(key string) (<-chan T, func()) {
	return b.subscribe(key)
}
