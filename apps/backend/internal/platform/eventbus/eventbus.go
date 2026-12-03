// Package eventbus is the in-process event bus the api, scheduler and hub
// modules talk over. It satisfies the internal/core messaging ports and has two
// layers:
//
//   - a best-effort fan-out / named-group / request-reply layer; and
//   - an in-memory at-least-once work queue for the queued topic sets (the
//     dispatch queue, the notification queue, runner events and service
//     commands).
//
// Both layers are pure in-memory and lossy on crash by design: the whole station
// runs in one process, so a crash takes down every module at once, and the
// scheduler's restart recovery re-derives any in-flight work (see workQueue).
// There is deliberately no persisted outbox.
//
// Queue capture: any publish whose topic matches a queued topic set is
// enqueued at-least-once (and still delivered in-memory to live subscribers), so
// call sites need not track which publisher variant they used.
//
// Payloads are msgpack-encoded on publish (internal/platform/wire), so each
// subscriber decodes its own copy and no mutable value crosses modules.
package eventbus

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/wire"
)

// Bus is the in-process event bus. It satisfies core.Subscriber, core.Replier,
// core.Requester, and core.QueueConsumerFactory directly, and exposes the two
// publisher variants via Publisher()/QueuePublisher().
type Bus struct {
	core *coreBus
	// lanes holds one work queue per queued topic set, so a backlog in one
	// (an org's flood of notifications) never slows claims in the other.
	lanes  []lane
	logger *slog.Logger
	done   chan struct{}
}

// Open builds the bus. It takes no external resources: everything is
// in process memory.
func Open(logger *slog.Logger) *Bus {
	if logger == nil {
		logger = slog.Default()
	}
	b := &Bus{
		core:   newCoreBus(),
		logger: logger,
		done:   make(chan struct{}),
		// The queued topic sets: any publish matching these is enqueued
		// at-least-once (the queue-capture rule).
		lanes: []lane{
			{tokens(msg.TopicFilterCmdExecutionAll), newWorkQueue(logger)}, // cmd.execution.>
			{tokens(msg.TopicNotificationRaisedAll), newWorkQueue(logger)}, // events.notification.*.raised
			// A reconnect re-declares the daemon's services off these two: a
			// fleet reconnecting at once must not drop any.
			{tokens(msg.TopicFilterEventsRunner), newWorkQueue(logger)},  // events.runner.>
			{tokens(msg.TopicFilterCmdServiceAll), newWorkQueue(logger)}, // cmd.service.>
		},
	}
	// Each org raises notifications on a topic of its own: one org's flood
	// stops at maxQueuedNotifications instead of growing the queue
	// unbounded. The command lane has no cap: dispatch and stop are one topic
	// for every org, and a dropped report would never be acked.
	b.lanes[1].q.maxPerTopic = maxQueuedNotifications
	// One delivery per org at a time: an org whose channels hang can hold
	// one notify consumer loop, never all of them (and its own
	// notifications still go out in order).
	b.lanes[1].q.maxLeasedPerTopic = 1
	// One runner's service commands go out in order: a start must not land
	// after a later stop.
	b.lanes[3].q.maxLeasedPerTopic = 1
	go b.reapLoop()
	return b
}

// Close stops the reaper. Consumer/subscription goroutines are bound to their
// own ctx and must already be stopping.
func (b *Bus) Close() {
	close(b.done)
}

func (b *Bus) reapLoop() {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-b.done:
			return
		case <-ticker.C:
			for _, l := range b.lanes {
				l.q.reapOlderThan(queueMaxAge)
			}
		}
	}
}

// maxQueuedNotifications caps one org's notifications waiting for delivery.
const maxQueuedNotifications = 1000

// lane is one queued topic set and its work queue.
type lane struct {
	filter []string
	q      *workQueue
}

// laneFor returns the work queue that captures topic, nil when none does.
// A consumer's filter is looked up the same way: its wildcards match the
// lane filter's own.
func (b *Bus) laneFor(topic string) *workQueue {
	st := tokens(topic)
	for _, l := range b.lanes {
		if match(st, l.filter) {
			return l.q
		}
	}
	return nil
}

// --- core.Subscriber / core.Replier / core.Requester ---

// Subscribe implements core.Subscriber.
func (b *Bus) Subscribe(ctx context.Context, topic, queue string, handler core.MessageHandler) error {
	return b.core.subscribe(ctx, topic, queue, handler)
}

// SubscribeReply implements core.Replier.
func (b *Bus) SubscribeReply(ctx context.Context, topic, queue string, handler core.ReplyHandler) error {
	return b.core.subscribeReply(ctx, topic, queue, handler)
}

// Request implements core.Requester.
func (b *Bus) Request(ctx context.Context, topic string, data []byte, timeout time.Duration) ([]byte, error) {
	return b.core.request(ctx, topic, data, timeout)
}

// --- core.QueueConsumerFactory ---

// NewQueueConsumer implements core.QueueConsumerFactory. The consumer claims
// entries matching its FilterTopic from the shared in-process work queue; an
// in-flight claim is held by its goroutine, never persisted.
func (b *Bus) NewQueueConsumer(_ context.Context, cfg core.QueueConsumerConfig) (core.QueueConsumer, error) {
	q := b.laneFor(cfg.FilterTopic)
	if q == nil {
		return nil, fmt.Errorf("eventbus: no queue captures %q", cfg.FilterTopic)
	}
	return &queueConsumer{
		q:            q,
		cfg:          cfg,
		filterTokens: tokens(cfg.FilterTopic),
	}, nil
}

// --- publishers ---

// Publisher returns the best-effort publish port (core.EventPublisher).
func (b *Bus) Publisher() core.EventPublisher { return corePublisher{b} }

// QueuePublisher returns the queued publish port.
func (b *Bus) QueuePublisher() core.QueuePublisher { return queuePublisher{b} }

type corePublisher struct{ b *Bus }

// Publish delivers to live subscribers and, for a queued topic, also enqueues.
func (p corePublisher) Publish(_ context.Context, topic string, payload any) error {
	data, err := wire.Encode(payload)
	if err != nil {
		return err
	}
	p.b.core.deliver(topic, data)
	if q := p.b.laneFor(topic); q != nil {
		q.publish(topic, data)
	}
	return nil
}

type queuePublisher struct{ b *Bus }

// Publish enqueues and also delivers to any live subscribers on the topic.
func (p queuePublisher) Publish(_ context.Context, topic string, payload any) error {
	data, err := wire.Encode(payload)
	if err != nil {
		return err
	}
	q := p.b.laneFor(topic)
	if q == nil {
		return fmt.Errorf("eventbus: %q is not a queued topic", topic)
	}
	q.publish(topic, data)
	p.b.core.deliver(topic, data)
	return nil
}

// ensure Bus satisfies the consume-side ports at compile time.
var (
	_ core.Subscriber           = (*Bus)(nil)
	_ core.Replier              = (*Bus)(nil)
	_ core.Requester            = (*Bus)(nil)
	_ core.QueueConsumerFactory = (*Bus)(nil)
)
