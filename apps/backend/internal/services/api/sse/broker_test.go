package sse

import (
	"context"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/wire"
)

// fakeSub captures the per-topic handlers so tests can inject messages without
// booting a real event bus. It satisfies core.Subscriber.
type fakeSub struct {
	mu       sync.Mutex
	handlers map[string]core.MessageHandler
}

func newFakeSub() *fakeSub { return &fakeSub{handlers: map[string]core.MessageHandler{}} }

func (f *fakeSub) Subscribe(_ context.Context, topic, _ string, h core.MessageHandler) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.handlers[topic] = h
	return nil
}

func (f *fakeSub) deliver(topic string, ev msg.ExecutionLogEvent) {
	f.deliverEncoded(topic, ev)
}

func (f *fakeSub) deliverUpdate(topic string, ev msg.ExecutionUpdateEvent) {
	f.deliverEncoded(topic, ev)
}

func (f *fakeSub) deliverEncoded(topic string, payload any) {
	f.mu.Lock()
	h := f.handlers[topic]
	f.mu.Unlock()
	if h == nil {
		return
	}
	data, err := wire.Encode(payload)
	if err != nil {
		panic(err)
	}
	h(core.InboundMessage{Topic: topic, Data: data})
}

func recvWithTimeout(t *testing.T, ch <-chan msg.ExecutionLogEvent, d time.Duration) (msg.ExecutionLogEvent, bool) {
	t.Helper()
	select {
	case ev, ok := <-ch:
		return ev, ok
	case <-time.After(d):
		return msg.ExecutionLogEvent{}, false
	}
}

func TestBroker_StartSubscribesLogTopic(t *testing.T) {
	sub := newFakeSub()
	b := NewBroker(sub, slog.New(slog.DiscardHandler))
	if err := b.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if _, ok := sub.handlers[msg.TopicExecutionLog]; !ok {
		t.Errorf("missing subscription for %s", msg.TopicExecutionLog)
	}
}

func TestBroker_FanoutByExecutionID(t *testing.T) {
	sub := newFakeSub()
	b := NewBroker(sub, slog.New(slog.DiscardHandler))
	if err := b.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}

	chA1, cancelA1 := b.Subscribe(LogStreamKey("org-1", "exe-A"))
	chA2, cancelA2 := b.Subscribe(LogStreamKey("org-1", "exe-A"))
	chB, cancelB := b.Subscribe(LogStreamKey("org-1", "exe-B"))
	defer cancelA1()
	defer cancelA2()
	defer cancelB()

	sub.deliver(msg.TopicExecutionLog, logEvent("exe-A", 5, "stdout", "hi"))

	for _, ch := range []<-chan msg.ExecutionLogEvent{chA1, chA2} {
		ev, ok := recvWithTimeout(t, ch, time.Second)
		if !ok || len(ev.Lines) != 1 || ev.Lines[0].N != 5 || ev.Lines[0].Text != "hi" {
			t.Errorf("missing or bad event on exe-A viewer: %+v ok=%v", ev, ok)
		}
	}
	if _, ok := recvWithTimeout(t, chB, 50*time.Millisecond); ok {
		t.Errorf("exe-B viewer should not have received exe-A event")
	}
}

// A daemon naming another org's execution ID must not reach that org's
// viewers: the hub stamps events with the sending daemon's org.
func TestBroker_IgnoresOtherOrgsEvent(t *testing.T) {
	sub := newFakeSub()
	b := NewBroker(sub, slog.New(slog.DiscardHandler))
	if err := b.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	ch, cancel := b.Subscribe(LogStreamKey("org-1", "exe-A"))
	defer cancel()

	ev := logEvent("exe-A", 1, "stdout", "injected")
	ev.OrgID = "org-2"
	sub.deliver(msg.TopicExecutionLog, ev)
	if got, ok := recvWithTimeout(t, ch, 50*time.Millisecond); ok {
		t.Fatalf("org-1 viewer received org-2's event: %+v", got)
	}
}

func TestBroker_UnsubscribeRemovesViewer(t *testing.T) {
	sub := newFakeSub()
	b := NewBroker(sub, slog.New(slog.DiscardHandler))
	if err := b.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	ch, cancel := b.Subscribe(LogStreamKey("org-1", "exe-1"))
	cancel()
	cancel() // idempotent: no double-close panic

	sub.deliver(msg.TopicExecutionLog, logEvent("exe-1", 1, "stdout", "x"))

	if _, ok := <-ch; ok {
		t.Errorf("expected channel closed; got value")
	}

	b.mu.Lock()
	leftover := len(b.viewers)
	b.mu.Unlock()
	if leftover != 0 {
		t.Errorf("viewers map not cleaned up: %d entries", leftover)
	}
}

func TestBroker_NonBlockingSendOnFullBuffer(t *testing.T) {
	sub := newFakeSub()
	b := NewBroker(sub, slog.New(slog.DiscardHandler))
	if err := b.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	_, cancel := b.Subscribe(LogStreamKey("org-1", "exe-slow"))
	defer cancel()

	// Push more than the channel buffer (64) without draining; the broker
	// should drop the overflow rather than block forever.
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 200; i++ {
			sub.deliver(msg.TopicExecutionLog, logEvent("exe-slow", int64(i), "stdout", ""))
		}
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("broker blocked on slow viewer")
	}
}

func TestBroker_IgnoresEventWithoutExecutionID(t *testing.T) {
	sub := newFakeSub()
	b := NewBroker(sub, slog.New(slog.DiscardHandler))
	if err := b.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	ch, cancel := b.Subscribe(LogStreamKey("org-1", "exe-1"))
	defer cancel()

	sub.deliver(msg.TopicExecutionLog, logEvent("", 0, "stdout", "x"))

	if _, ok := recvWithTimeout(t, ch, 50*time.Millisecond); ok {
		t.Errorf("expected no delivery for blank executionID")
	}
}

// logEvent builds a one-line live-tail batch event for tests.
func logEvent(executionID string, n int64, stream, text string) msg.ExecutionLogEvent {
	return msg.ExecutionLogEvent{
		OrgID:       "org-1",
		ExecutionID: executionID,
		Lines:       []msg.LogLine{{N: n, Stream: stream, Text: text}},
	}
}
