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
	"github.com/runwisp/station-backend/internal/testutil/pubrec"
)

func TestHandler_KeepaliveFrame(t *testing.T) {
	ch := make(chan msg.ExecutionLogEvent, 1)
	h := NewHandler(HandlerDeps{
		Broker:    &stubBroker{ch: ch},
		Publisher: &pubrec.Publisher{},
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
	pub := &pubrec.Publisher{}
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
	for _, c := range pub.Events() {
		if c.Topic != listenTopic {
			continue
		}
		cmd, ok := c.Payload.(msg.LogListenCmd)
		if !ok {
			t.Fatalf("listen payload type=%T", c.Payload)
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
	pub := &pubrec.Publisher{}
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

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(pub.Events()) >= 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	calls := pub.Events()
	var listenViewer, stopViewer string
	for _, c := range calls {
		switch c.Topic {
		case msg.TopicLogListen("org-1", "rnr-1"):
			if cmd, ok := c.Payload.(msg.LogListenCmd); ok {
				listenViewer = cmd.ViewerID
			}
		case msg.TopicLogStop("org-1", "rnr-1"):
			if cmd, ok := c.Payload.(msg.LogStopCmd); ok {
				stopViewer = cmd.ViewerID
			}
		}
	}
	if listenViewer == "" || stopViewer == "" {
		t.Fatalf("missing viewerId: listen=%q stop=%q", listenViewer, stopViewer)
	}
	if listenViewer != stopViewer {
		t.Fatalf("stop viewerId %q != listen viewerId %q", stopViewer, listenViewer)
	}
}

func TestHandler_ReplayPageEmittedBeforeLive(t *testing.T) {
	ch := make(chan msg.ExecutionLogEvent, 2)
	pub := &pubrec.Publisher{}
	rp := &stubReplay{
		page: logreplay.Page{Lines: []msg.LogLine{
			{N: 40, Stream: "stdout", Text: "histA"},
			{N: 41, Stream: "stdout", Text: "histB"},
		}},
	}
	h := NewHandler(HandlerDeps{
		Broker:    &stubBroker{ch: ch},
		Publisher: pub,
		Replay:    rp,
	})
	h.keepalive = time.Hour
	sess := session("org-1", []string{"logs.read"})
	srv := newServer(h, map[string]core.Session{sess.ID: sess})
	tsrv := httptest.NewServer(srv)
	defer tsrv.Close()

	// A live line overlapping the replay page (n=41) must be deduped; the
	// next one (n=42) flows through.
	go func() {
		time.Sleep(20 * time.Millisecond)
		ch <- logEvent("exe-1", 41, "stdout", "histB")
		ch <- logEvent("exe-1", 42, "stdout", "fresh")
	}()

	req, _ := http.NewRequest(http.MethodGet,
		tsrv.URL+"/api/v1/orgs/org-1/runners/rnr-1/runs/exe-1/logs/stream?fromLine=-2", nil)
	req.AddCookie(&http.Cookie{Name: "runwisp_session", Value: sess.ID})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	defer resp.Body.Close()

	frames := readSSEEvents(t, resp.Body, 2)
	if len(frames) != 2 {
		t.Fatalf("frames=%d", len(frames))
	}
	if len(frames[0].Lines) != 2 || frames[0].Lines[0].Text != "histA" || frames[0].Lines[1].N != 41 {
		t.Errorf("replay frame = %+v", frames[0])
	}
	if len(frames[1].Lines) != 1 || frames[1].Lines[0].N != 42 || frames[1].Lines[0].Text != "fresh" {
		t.Errorf("live frame (dedup failed?) = %+v", frames[1])
	}
	if rp.called != 1 {
		t.Errorf("replay calls=%d", rp.called)
	}
	if rp.inputs[0].FromLine != -2 {
		t.Errorf("fromLine=%d want -2", rp.inputs[0].FromLine)
	}
	// The live stream is asked for from the line after the replay page.
	calls := pub.Events()
	if len(calls) == 0 || calls[0].Topic != msg.TopicLogListen("org-1", "rnr-1") {
		t.Fatalf("first publish = %+v", calls)
	}
	if got := calls[0].Payload.(msg.LogListenCmd).FromLine; got != 42 {
		t.Errorf("listen fromLine=%d want 42", got)
	}
}

func TestHandler_ReplayFinalEndsStream(t *testing.T) {
	pub := &pubrec.Publisher{}
	rp := &stubReplay{
		page: logreplay.Page{
			Lines: []msg.LogLine{{N: 0, Stream: "stdout", Text: "done run"}},
			Final: true,
		},
	}
	h := NewHandler(HandlerDeps{
		Broker:    &stubBroker{ch: make(chan msg.ExecutionLogEvent, 1)},
		Publisher: pub,
		Replay:    rp,
	})
	h.keepalive = time.Hour
	sess := session("org-1", []string{"logs.read"})
	srv := newServer(h, map[string]core.Session{sess.ID: sess})
	tsrv := httptest.NewServer(srv)
	defer tsrv.Close()

	req, _ := http.NewRequest(http.MethodGet,
		tsrv.URL+"/api/v1/orgs/org-1/runners/rnr-1/runs/exe-1/logs/stream", nil)
	req.AddCookie(&http.Cookie{Name: "runwisp_session", Value: sess.ID})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	defer resp.Body.Close()

	frames := readSSEEvents(t, resp.Body, 1)
	if len(frames) != 1 || !frames[0].Final || len(frames[0].Lines) != 1 {
		t.Fatalf("frames=%+v", frames)
	}

	// Drain to EOF so the handler's stop publish can't race the assertion.
	_, _ = io.Copy(io.Discard, resp.Body)
	calls := pub.Events()
	// The replay already held the whole log: no live stream is asked for.
	if len(calls) != 1 || calls[0].Topic != msg.TopicLogStop("org-1", "rnr-1") {
		t.Errorf("expected only log.stop, calls=%+v", calls)
	}
}

func TestHandler_RejectsBadFromLine(t *testing.T) {
	h := NewHandler(HandlerDeps{
		Broker:    &stubBroker{ch: make(chan msg.ExecutionLogEvent, 1)},
		Publisher: &pubrec.Publisher{},
	})
	sess := session("org-1", []string{"logs.read"})
	srv := newServer(h, map[string]core.Session{sess.ID: sess})

	rr := httptest.NewRecorder()
	srv.ServeHTTP(rr, newRequest("org-1", "rnr-1", "exe-1", "abc", &sess))
	if rr.Code != http.StatusBadRequest {
		t.Errorf("status=%d want 400", rr.Code)
	}
}
