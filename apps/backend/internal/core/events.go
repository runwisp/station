package core

import "context"

// EventPublisher fires a single best-effort event with a topic + payload.
// The implementation msgpack-encodes payload via wire.Encode on publish, so
// every subscriber decodes its own copy.
//
// Best-effort: callers should treat publish failure as non-fatal (the data
// plane state is committed already; the consumer reconciles via timeout).
type EventPublisher interface {
	Publish(ctx context.Context, topic string, payload any) error
}

// QueuePublisher marks the queued publish slot: an alias of EventPublisher
// (identical method set, so one fake satisfies both), named so the wiring
// documents which slots need the queued impl. The queued publisher hands the
// message to a work queue, which redelivers it until a consumer acks it.
// Reserved for
// the dispatch queue (the terminal-report copy); the topic must belong
// to that queue.
type QueuePublisher = EventPublisher
