package eventbus

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/msg"
)

var errFail = errors.New("handler failed")

func TestQueueClaimAckRemoves(t *testing.T) {
	q := newWorkQueue(slog.Default())
	q.publish("cmd.execution.enqueue.org1", []byte("payload"))

	ft := tokens("cmd.execution.enqueue.>")
	batch := q.claim(ft, 8)
	if len(batch) != 1 || batch[0].numDelivered != 1 {
		t.Fatalf("claim got %d entries, numDelivered=%v", len(batch), batch)
	}
	q.ack(batch[0].seq)

	// After ack the entry is gone; a fresh claim sees nothing.
	if again := q.claim(ft, 8); len(again) != 0 {
		t.Fatalf("expected empty after ack, got %d", len(again))
	}
}

func TestQueueInflightInvisible(t *testing.T) {
	q := newWorkQueue(slog.Default())
	q.publish("cmd.execution.enqueue.org1", []byte("payload"))
	ft := tokens("cmd.execution.enqueue.>")

	if first := q.claim(ft, 8); len(first) != 1 {
		t.Fatalf("first claim len=%d", len(first))
	}
	// A claimed-but-unacked entry is held in flight by its consumer, so a
	// concurrent claim must not also see it.
	if mid := q.claim(ft, 8); len(mid) != 0 {
		t.Fatalf("expected in-flight entry invisible, got %d", len(mid))
	}
}

func TestQueueNakParksForAckWait(t *testing.T) {
	q := newWorkQueue(slog.Default())
	// Drive a controllable clock so AckWait parking is deterministic.
	now := time.Unix(1_000_000, 0).UTC()
	q.now = func() time.Time { return now }

	q.publish("cmd.execution.report.org1", []byte("x"))
	ft := tokens("cmd.execution.report.>")
	first := q.claim(ft, 8)
	if len(first) != 1 {
		t.Fatalf("first claim len=%d", len(first))
	}
	q.redeliver(first[0].seq, 30*time.Second) // nak → parked for AckWait

	// Still inside AckWait → invisible.
	now = now.Add(10 * time.Second)
	if mid := q.claim(ft, 8); len(mid) != 0 {
		t.Fatalf("expected invisible within AckWait, got %d", len(mid))
	}

	// AckWait lapsed → redelivered with incremented delivery count.
	now = now.Add(25 * time.Second)
	redel := q.claim(ft, 8)
	if len(redel) != 1 {
		t.Fatalf("redeliver claim len=%d", len(redel))
	}
	if redel[0].numDelivered != 2 {
		t.Fatalf("numDelivered=%d want 2", redel[0].numDelivered)
	}
}

func TestQueueRedeliverImmediate(t *testing.T) {
	q := newWorkQueue(slog.Default())
	q.publish("cmd.execution.enqueue.org1", []byte("y"))
	ft := tokens("cmd.execution.enqueue.>")

	batch := q.claim(ft, 8)
	if len(batch) != 1 {
		t.Fatalf("claim len=%d", len(batch))
	}
	// nak with no AckWait → immediately visible again.
	q.redeliver(batch[0].seq, 0)
	again := q.claim(ft, 8)
	if len(again) != 1 || again[0].numDelivered != 2 {
		t.Fatalf("expected immediate redelivery, got %v", again)
	}
}

// TestQueueConsumerLoopQuiescent guards against a busy loop: two consumers
// with distinct filters that, once drained, must stop re-scanning the queue.
// An unconditional doorbell re-broadcast would spin them at 100% CPU,
// re-running claim() thousands of times on an empty queue.
func TestQueueConsumerLoopQuiescent(t *testing.T) {
	q := newWorkQueue(slog.Default())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	mk := func(filter string) *queueConsumer {
		return &queueConsumer{
			q:            q,
			cfg:          core.QueueConsumerConfig{Consumer: filter, Batch: 8},
			filterTokens: tokens(filter),
		}
	}
	noop := func(context.Context, core.InboundMessage) error { return nil }
	go mk("cmd.execution.enqueue.>").Run(ctx, noop)
	go mk("events.notification.*.raised").Run(ctx, noop)

	// One message for the first consumer; let both wake, drain, and settle.
	q.publish("cmd.execution.enqueue.org1", []byte("p"))
	time.Sleep(100 * time.Millisecond)

	before := q.claimCount()
	// A quiescent loop must not claim while nothing is published.
	time.Sleep(150 * time.Millisecond)
	if delta := q.claimCount() - before; delta > 0 {
		t.Fatalf("consumer loop is spinning: %d claims during a 150ms idle window", delta)
	}
}

func TestQueueConsumerDropsAfterMaxDeliver(t *testing.T) {
	q := newWorkQueue(slog.Default())
	q.publish("events.notification.org1.raised", []byte("n"))
	ft := tokens("events.notification.*.raised")
	c := &queueConsumer{
		q: q,
		cfg: core.QueueConsumerConfig{
			Consumer:   "notify",
			Batch:      8,
			MaxDeliver: 3,
			AckWait:    0, // immediately re-claimable
		},
		filterTokens: ft,
	}
	failing := func(context.Context, core.InboundMessage) error { return errFail }

	// Each drain claims and naks; after MaxDeliver deliveries it is dropped.
	for i := range 3 {
		if n := c.drainOnce(context.Background(), failing); n != 1 {
			t.Fatalf("drain %d handled %d want 1", i, n)
		}
	}
	// 4th drain finds nothing: dropped on the 3rd (numDelivered==MaxDeliver).
	if n := c.drainOnce(context.Background(), failing); n != 0 {
		t.Fatalf("expected drop after MaxDeliver, still %d in queue", n)
	}
}

// A panicking handler is a failed delivery, not a crash: the message is
// redelivered and dropped after MaxDeliver like any other failure.
func TestQueueConsumerSurvivesPanic(t *testing.T) {
	q := newWorkQueue(slog.Default())
	q.publish("events.notification.org1.raised", []byte("n"))
	c := &queueConsumer{
		q:            q,
		cfg:          core.QueueConsumerConfig{Consumer: "notify", Batch: 8, MaxDeliver: 2},
		filterTokens: tokens("events.notification.*.raised"),
	}
	panicking := func(context.Context, core.InboundMessage) error { panic("bad message") }
	for range 2 {
		if n := c.drainOnce(context.Background(), panicking); n != 1 {
			t.Fatalf("drain handled %d want 1", n)
		}
	}
	if n := c.drainOnce(context.Background(), panicking); n != 0 {
		t.Fatalf("expected drop after MaxDeliver, still %d in queue", n)
	}
}

// TestQueueWakesTheRightConsumer: a publish wakes the consumer whose filter
// matches, promptly, even with an idle consumer on another filter. With one
// shared doorbell the other consumer could swallow the ring and leave the
// right one asleep until its 1s tick.
func TestQueueWakesTheRightConsumer(t *testing.T) {
	q := newWorkQueue(slog.Default())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	got := map[string]chan struct{}{
		"cmd.execution.enqueue.>":      make(chan struct{}, 1),
		"events.notification.*.raised": make(chan struct{}, 1),
	}
	for filter, ch := range got {
		c := &queueConsumer{q: q, cfg: core.QueueConsumerConfig{Consumer: filter, Batch: 8}, filterTokens: tokens(filter)}
		go c.Run(ctx, func(context.Context, core.InboundMessage) error { ch <- struct{}{}; return nil })
	}
	time.Sleep(20 * time.Millisecond) // both idle on their bells

	for i := range 10 {
		topic, filter := "events.notification.org1.raised", "events.notification.*.raised"
		if i%2 == 0 {
			topic, filter = "cmd.execution.enqueue.org1", "cmd.execution.enqueue.>"
		}
		q.publish(topic, []byte("p"))
		select {
		case <-got[filter]:
		case <-time.After(300 * time.Millisecond):
			t.Fatalf("publish %d to %s not handled within 300ms", i, topic)
		}
	}
}

// TestQueueNakRedeliveredAfterAckWait: a nak'd message comes back once its
// AckWait lapses, driven by the consumer's redelivery timer (no polling tick).
func TestQueueNakRedeliveredAfterAckWait(t *testing.T) {
	q := newWorkQueue(slog.Default())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := &queueConsumer{
		q:            q,
		cfg:          core.QueueConsumerConfig{Consumer: "c", Batch: 8, AckWait: 50 * time.Millisecond},
		filterTokens: tokens("cmd.execution.report.>"),
	}
	var calls atomic.Int32
	done := make(chan struct{})
	go c.Run(ctx, func(context.Context, core.InboundMessage) error {
		if calls.Add(1) == 1 {
			return errFail
		}
		close(done)
		return nil
	})
	start := time.Now()
	q.publish("cmd.execution.report.org1", []byte("r"))
	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
		t.Fatalf("nak'd message not redelivered within 500ms (%d calls)", calls.Load())
	}
	if el := time.Since(start); el < 50*time.Millisecond {
		t.Errorf("redelivered after %v, before AckWait", el)
	}
}

// Notifications queue apart from commands, so a backlog of them never
// slows a dispatch claim, and one org's backlog stops at
// maxQueuedNotifications while other orgs' still queue.
func TestNotificationLaneIsolatedAndCappedPerOrg(t *testing.T) {
	b := Open(slog.New(slog.DiscardHandler))
	defer b.Close()
	ctx := t.Context()
	pub := b.QueuePublisher()
	for range maxQueuedNotifications + 5 {
		if err := pub.Publish(ctx, msg.TopicNotificationRaised("flood"), struct{}{}); err != nil {
			t.Fatal(err)
		}
	}
	_ = pub.Publish(ctx, msg.TopicNotificationRaised("calm"), struct{}{})
	_ = pub.Publish(ctx, msg.TopicExecutionDispatch, struct{}{})

	notes, cmds := b.laneFor(msg.TopicNotificationRaisedAll), b.laneFor(msg.TopicExecutionDispatch)
	if notes == cmds {
		t.Fatal("notifications and commands share a queue")
	}
	if n := len(notes.msgs); n != maxQueuedNotifications+1 {
		t.Errorf("notification lane holds %d, want %d", n, maxQueuedNotifications+1)
	}
	if n := len(cmds.msgs); n != 1 {
		t.Errorf("command lane holds %d, want 1", n)
	}
	// Acking frees room for the org's next notification.
	got := notes.claim(tokens(msg.TopicNotificationRaisedAll), 1)
	notes.ack(got[0].seq)
	_ = pub.Publish(ctx, msg.TopicNotificationRaised("flood"), struct{}{})
	if n := len(notes.msgs); n != maxQueuedNotifications+1 {
		t.Errorf("after an ack the lane holds %d, want %d", n, maxQueuedNotifications+1)
	}
	if err := pub.Publish(ctx, "events.other", struct{}{}); err == nil {
		t.Error("queued publish of a topic no queue captures succeeded")
	}
}

// An org with a notification in delivery gets no second one leased until the
// first is acked or nak'd, so its slow channels hold one consumer loop and
// the next claim serves another org.
func TestNotificationLeasedOnePerOrg(t *testing.T) {
	b := Open(slog.New(slog.DiscardHandler))
	defer b.Close()
	ctx := t.Context()
	pub := b.QueuePublisher()
	for range 3 {
		_ = pub.Publish(ctx, msg.TopicNotificationRaised("slow"), struct{}{})
	}
	_ = pub.Publish(ctx, msg.TopicNotificationRaised("calm"), struct{}{})
	notes, filter := b.laneFor(msg.TopicNotificationRaisedAll), tokens(msg.TopicNotificationRaisedAll)

	first := notes.claim(filter, 10)
	if len(first) != 2 || first[0].topic == first[1].topic {
		t.Fatalf("claimed %v, want one per org", first)
	}
	if again := notes.claim(filter, 10); len(again) != 0 {
		t.Fatalf("claimed %v while each org has one in delivery", again)
	}
	notes.redeliver(first[0].seq, 0) // nak'd: visible again, lease freed
	if got := notes.claim(filter, 10); len(got) != 1 || got[0].topic != first[0].topic {
		t.Fatalf("after a nak claimed %v, want the org's next one", got)
	}
}

// claimCount returns how many times claim() has run.
func (q *workQueue) claimCount() int64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.claims
}
