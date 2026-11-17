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

	// Verify the publish carried the request through with the line window.
	calls := pub.snapshot()
	if len(calls) != 1 {
		t.Fatalf("publishes=%d", len(calls))
	}
	if calls[0].topic != msg.TopicLogRequest("org-1", "rnr-1") {
		t.Errorf("topic=%q", calls[0].topic)
	}
	cmd, ok := calls[0].payload.(msg.LogReplayCmd)
	if !ok {
		t.Fatalf("payload type=%T", calls[0].payload)
	}
	if cmd.RequestID != "req-fixed" || cmd.FromLine != -2 || cmd.Limit != 2 {
		t.Errorf("cmd=%+v", cmd)
	}
}

func TestReplay_TimeoutWithoutReply(t *testing.T) {
	svc := New(Deps{Publisher: &recPublisher{}, Bus: newFakeSub()})
	svc.timeout = 30 * time.Millisecond

	_, err := svc.Replay(context.Background(), Input{
		OrgID: "org-1", RunnerID: "rnr-1", ExecutionID: "exe-1",
	})
	if err == nil {
		t.Fatalf("expected timeout error")
	}
}

func TestReplay_RejectsMissingFields(t *testing.T) {
	svc := New(Deps{Publisher: &recPublisher{}, Bus: newFakeSub()})
	_, err := svc.Replay(context.Background(), Input{})
	if err == nil {
		t.Fatalf("expected validation error")
	}
}

func TestReplay_PublishErrorSurfaces(t *testing.T) {
	svc := New(Deps{Publisher: &errPublisher{}, Bus: newFakeSub()})
	svc.timeout = time.Second
	_, err := svc.Replay(context.Background(), Input{
		OrgID: "org-1", RunnerID: "rnr-1", ExecutionID: "exe-1",
	})
	if err == nil {
		t.Fatalf("expected publish error")
	}
}

type noConns struct{}

func (noConns) ListForOrg(context.Context, string, string) ([]domain.RunnerConnection, error) {
	return nil, nil
}

// An offline runner fails fast instead of waiting out the reply timeout.
func TestReplay_OfflineRunnerFailsFast(t *testing.T) {
	pub := &recPublisher{}
	svc := New(Deps{Publisher: pub, Bus: newFakeSub(), Live: noConns{}})
	_, err := svc.Replay(context.Background(), Input{OrgID: "o", RunnerID: "r", ExecutionID: "e"})
	if !errors.Is(err, core.ErrRunnerOffline) {
		t.Fatalf("err = %v, want ErrRunnerOffline", err)
	}
}

type liveConns []domain.RunnerConnection

func (l liveConns) ListForOrg(context.Context, string, string) ([]domain.RunnerConnection, error) {
	return l, nil
}

type ranBy struct{ connID, fingerprint string }

func (r ranBy) RunDaemon(context.Context, string, string) (string, string, error) {
	return r.connID, r.fingerprint, nil
}

func liveConn(id, fp string) domain.RunnerConnection {
	return domain.RunnerConnection{ID: id, Fingerprint: &fp}
}

// The request names the daemon that ran the run, matched by connection or by
// fingerprint after a reconnect, and fails fast once that daemon is gone even
// while another daemon of the runner is connected.
func TestReplay_AddressesTheDaemonThatRanTheRun(t *testing.T) {
	cases := []struct {
		name    string
		live    liveConns
		wantErr error
	}{
		{"same connection", liveConns{liveConn("c-2", "fp-2"), liveConn("c-1", "fp-1")}, nil},
		{"reconnected", liveConns{liveConn("c-2", "fp-2"), liveConn("c-3", "fp-1")}, nil},
		{"daemon gone", liveConns{liveConn("c-2", "fp-2")}, core.ErrRunDaemonOffline},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pub := &recPublisher{}
			svc := New(Deps{Publisher: pub, Bus: newFakeSub(), Live: tc.live, Runs: ranBy{"c-1", "fp-1"}})
			svc.timeout = 10 * time.Millisecond
			_, err := svc.Replay(context.Background(), Input{OrgID: "o", RunnerID: "r", ExecutionID: "e"})
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) || len(pub.calls) != 0 {
					t.Fatalf("err = %v, publishes = %d; want %v and none", err, len(pub.calls), tc.wantErr)
				}
				return
			}
			if !errors.Is(err, ErrNoReply) || len(pub.calls) != 1 {
				t.Fatalf("err = %v, publishes = %d; want a timeout after one publish", err, len(pub.calls))
			}
			want := msg.RunDaemon{ConnectionID: "c-1", Fingerprint: "fp-1"}
			if got := pub.calls[0].payload.(msg.LogReplayCmd).Daemon; got != want {
				t.Fatalf("daemon = %+v, want %+v", got, want)
			}
		})
	}
}
