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

