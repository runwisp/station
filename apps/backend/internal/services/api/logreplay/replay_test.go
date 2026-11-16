package logreplay

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/wire"
)

// fakeSub captures subscriptions so tests can inject messages without booting
// a real event bus. It satisfies core.Subscriber.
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

func (f *fakeSub) deliver(topic string, ev msg.LogReplayChunkEvent) {
	f.mu.Lock()
	h := f.handlers[topic]
	f.mu.Unlock()
	if h == nil {
		return
	}
	data, err := wire.Encode(ev)
	if err != nil {
		panic(err)
	}
	h(core.InboundMessage{Topic: topic, Data: data})
}

type recordedPublish struct {
	topic   string
	payload any
}

type recPublisher struct {
	mu    sync.Mutex
	calls []recordedPublish
}

func (p *recPublisher) Publish(_ context.Context, topic string, payload any) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = append(p.calls, recordedPublish{topic: topic, payload: payload})
	return nil
}

func (p *recPublisher) snapshot() []recordedPublish {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]recordedPublish, len(p.calls))
	copy(out, p.calls)
	return out
}

type errPublisher struct{}

func (errPublisher) Publish(context.Context, string, any) error { return errors.New("boom") }

func TestReplay_RoundTrip(t *testing.T) {
	sub := newFakeSub()
	pub := &recPublisher{}
	svc := New(Deps{Publisher: pub, Bus: sub})
	svc.timeout = 500 * time.Millisecond
	svc.newID = func() string { return "req-fixed" }

	go func() {
		// Wait briefly for the subscription to land before delivering.
		time.Sleep(10 * time.Millisecond)
		sub.deliver(msg.TopicExecutionLogResponse("req-fixed"), msg.LogReplayChunkEvent{
			RequestID:   "req-fixed",
			ExecutionID: "exe-1",
			Lines: []msg.LogLine{
				{N: 40, Stream: "stdout", Text: "histA"},
				{N: 41, Stream: "stderr", Text: "histB"},
			},
			Final: true,
		})
	}()

	page, err := svc.Replay(context.Background(), Input{
		OrgID: "org-1", RunnerID: "rnr-1", ExecutionID: "exe-1", FromLine: -2, Limit: 2,
	})
	if err != nil {
		t.Fatalf("Replay: %v", err)
	}
	if len(page.Lines) != 2 || page.Lines[0].Text != "histA" || page.Lines[1].N != 41 || !page.Final {
		t.Errorf("page=%+v", page)
	}

