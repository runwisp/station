package sse

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/services/api/logreplay"
)

func TestHandler_KeepaliveFrame(t *testing.T) {
	ch := make(chan msg.ExecutionLogEvent, 1)
	h := NewHandler(HandlerDeps{
		Broker:    &stubBroker{ch: ch},
		Publisher: &recPublisher{},
	})
	h.keepalive = 30 * time.Millisecond

	sess := session("org-1", []string{"logs.read"})
	srv := newServer(h, map[string]core.Session{sess.ID: sess})
	tsrv := httptest.NewServer(srv)
	defer tsrv.Close()

	req, _ := http.NewRequest(http.MethodGet, tsrv.URL+"/api/v1/orgs/org-1/runners/rnr-1/runs/exe-1/logs/stream", nil)
	req.AddCookie(&http.Cookie{Name: "runwisp_session", Value: sess.ID})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	defer resp.Body.Close()

	// The next frame should be a keepalive: no lines, not final.
	frames := readSSEEvents(t, resp.Body, 1)
	if len(frames) < 1 {
		t.Fatalf("expected keepalive frame")
	}
	if len(frames[0].Lines) != 0 || frames[0].Final {
		t.Errorf("first frame should be keepalive, got %+v", frames[0])
	}
}

func TestHandler_KeepaliveRepublishesListen(t *testing.T) {
	// Level-triggered listen: each keepalive tick must re-publish cmd.log.listen
	// (carrying the same viewerId) so the hub re-asserts the daemon stream after
	// a reconnect and the live tail resumes within one keepalive interval.
	ch := make(chan msg.ExecutionLogEvent, 1)
	pub := &recPublisher{}
	h := NewHandler(HandlerDeps{
		Broker:    &stubBroker{ch: ch},
		Publisher: pub,
	})
	h.keepalive = 20 * time.Millisecond
	sess := session("org-1", []string{"logs.read"})
	srv := newServer(h, map[string]core.Session{sess.ID: sess})
	tsrv := httptest.NewServer(srv)
	defer tsrv.Close()

	req, _ := http.NewRequest(http.MethodGet, tsrv.URL+"/api/v1/orgs/org-1/runners/rnr-1/runs/exe-1/logs/stream", nil)
	req.AddCookie(&http.Cookie{Name: "runwisp_session", Value: sess.ID})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	defer resp.Body.Close()

	// Read a couple of keepalive frames so at least two ticks have fired.
	readSSEEvents(t, resp.Body, 2)

	// Count log.listen publishes: the initial one plus one per keepalive tick.
	listenTopic := msg.TopicLogListen("org-1", "rnr-1")
	var listens []msg.LogListenCmd
	for _, c := range pub.snapshot() {
		if c.topic != listenTopic {
			continue
		}
		cmd, ok := c.payload.(msg.LogListenCmd)
		if !ok {
			t.Fatalf("listen payload type=%T", c.payload)
		}
		listens = append(listens, cmd)
	}
	if len(listens) < 2 {
		t.Fatalf("log.listen publishes=%d want >=2 (initial + keepalive re-publish)", len(listens))
	}
	// Every listen carries the same non-empty viewerId for this stream.
	if listens[0].ViewerID == "" {
		t.Fatalf("listen carries empty viewerId")
	}
	for i, l := range listens {
		if l.ViewerID != listens[0].ViewerID {
			t.Fatalf("listen[%d].ViewerID=%q differs from first %q", i, l.ViewerID, listens[0].ViewerID)
		}
	}
}

func TestHandler_StopCarriesViewerID(t *testing.T) {
	// The stop published on exit must carry the same viewerId as the listens so
	// Hub removes exactly this viewer's lease (and not another tab's).
	ch := make(chan msg.ExecutionLogEvent, 1)
	pub := &recPublisher{}
	h := NewHandler(HandlerDeps{
		Broker:    &stubBroker{ch: ch},
		Publisher: pub,
	})
	h.keepalive = time.Hour
	sess := session("org-1", []string{"logs.read"})
	srv := newServer(h, map[string]core.Session{sess.ID: sess})
	tsrv := httptest.NewServer(srv)
	defer tsrv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet,
		tsrv.URL+"/api/v1/orgs/org-1/runners/rnr-1/runs/exe-1/logs/stream", nil)
	req.AddCookie(&http.Cookie{Name: "runwisp_session", Value: sess.ID})

	go func() { ch <- logEvent("exe-1", 0, "stdout", "live") }()

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	readSSEEvents(t, resp.Body, 1)
	cancel()
	_ = resp.Body.Close()

