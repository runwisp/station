package core

import (
	"context"
	"time"
)

// This file is the consume side of the event bus, the mirror of
// EventPublisher/QueuePublisher (the publish side). Modules depend on these
// interfaces, never on the bus implementation.
//
// Payloads are msgpack bytes (internal/platform/wire), encoded on publish: each
// subscriber decodes its own copy, so no mutable value is shared across module
// boundaries, and handlers can be tested from raw bytes. The bus never needs
// to know the payload shape.

// InboundMessage is a received message. NumDelivered is the 1-based delivery
// attempt for queue consumers (>1 means a redelivery); it is 0 for
// best-effort subscriptions, which are never redelivered.
type InboundMessage struct {
	Topic        string
	Data         []byte
	NumDelivered int
}

// MessageHandler processes a best-effort message. There is no ack: these
// subscriptions are fire-and-forget.
type MessageHandler func(InboundMessage)

// Subscriber registers best-effort subscriptions bound to ctx. An empty queue
// is fan-out (every subscriber receives every message); a non-empty queue
// names a group, and each message is handled once per group.
type Subscriber interface {
	Subscribe(ctx context.Context, topic, queue string, handler MessageHandler) error
}

// ReplyHandler answers a request with reply bytes. A nil/empty reply with a nil
// error means "no answer" (the requester times out); a non-nil error
// suppresses the reply.
type ReplyHandler func(InboundMessage) (reply []byte, err error)

// Replier answers requests on topic. queue names the responder group; each
// request is answered once.
type Replier interface {
	SubscribeReply(ctx context.Context, topic, queue string, handler ReplyHandler) error
}

// Requester sends one request and waits for a single reply. If timeout > 0 it
// bounds the wait; otherwise ctx's deadline governs.
type Requester interface {
	Request(ctx context.Context, topic string, data []byte, timeout time.Duration) ([]byte, error)
}

// QueueConsumerConfig describes an at-least-once work-queue consumer. Each
// message on a queue is handed to exactly one consumer whose FilterTopic
// matches it, and stays queued until that consumer acks it.
type QueueConsumerConfig struct {
	// Consumer is the consumer name.
	Consumer string
	// FilterTopic restricts which topics in the queue this consumer sees.
	FilterTopic string
	// Batch is how many messages to claim per fetch (<=0 means 1).
	Batch int
	// MaxDeliver caps redeliveries before the message is dropped.
	MaxDeliver int
	// AckWait is how long an unacked message stays claimed before it is
	// redelivered.
	AckWait time.Duration
}

// QueueHandler processes one queued message. A non-nil error redelivers
// (nak); nil acks.
type QueueHandler func(ctx context.Context, m InboundMessage) error

// QueueConsumer drives a single sequential consume loop until ctx is done.
type QueueConsumer interface {
	Run(ctx context.Context, handler QueueHandler) error
}

// QueueConsumerFactory creates queue consumers. Setting up the underlying
// queue is the factory's responsibility.
type QueueConsumerFactory interface {
	NewQueueConsumer(ctx context.Context, cfg QueueConsumerConfig) (QueueConsumer, error)
}
