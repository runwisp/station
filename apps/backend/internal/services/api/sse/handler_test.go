package sse

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/testutil/pubrec"
)

// ------------------------------------------------------------------
// Tests
// ------------------------------------------------------------------

func TestHandler_RejectsUnauthenticated(t *testing.T) {
	h := NewHandler(HandlerDeps{
		Broker:    &stubBroker{ch: make(chan msg.ExecutionLogEvent, 1)},
		Publisher: &pubrec.Publisher{},
	})
	srv := newServer(h, map[string]core.Session{})

	rr := httptest.NewRecorder()
	srv.ServeHTTP(rr, newRequest("org-1", "rnr-1", "exe-1", "", nil))

	if rr.Code != http.StatusUnauthorized {
		t.Errorf("status=%d want 401", rr.Code)
	}
}

// The caller's logs.read covers the path's org only; an execution of another
// org (not found in this one) must not stream.
func TestHandler_RejectsExecutionOfAnotherOrg(t *testing.T) {
	pub := &pubrec.Publisher{}
	h := NewHandler(HandlerDeps{
		Broker:    &stubBroker{ch: make(chan msg.ExecutionLogEvent, 1)},
		Publisher: pub,
		Status:    &stubStatus{err: fmt.Errorf("lookup: %w", core.ErrNotFound)},
	})
	sess := session("org-1", []string{"logs.read"})
	srv := newServer(h, map[string]core.Session{sess.ID: sess})

	rr := httptest.NewRecorder()
	srv.ServeHTTP(rr, newRequest("org-1", "rnr-1", "exe-of-org-2", "", &sess))

	if rr.Code != http.StatusNotFound {
		t.Errorf("status=%d want 404", rr.Code)
	}
}

func TestHandler_RejectsActiveOrgMismatch(t *testing.T) {
	h := NewHandler(HandlerDeps{
		Broker:    &stubBroker{ch: make(chan msg.ExecutionLogEvent, 1)},
		Publisher: &pubrec.Publisher{},
	})
	sess := session("other-org", []string{"logs.read"})
	srv := newServer(h, map[string]core.Session{sess.ID: sess})

	rr := httptest.NewRecorder()
	srv.ServeHTTP(rr, newRequest("org-1", "rnr-1", "exe-1", "", &sess))

	if rr.Code != http.StatusForbidden {
		t.Errorf("status=%d want 403", rr.Code)
	}
}

func TestHandler_RejectsMissingPermission(t *testing.T) {
	h := NewHandler(HandlerDeps{
		Broker:    &stubBroker{ch: make(chan msg.ExecutionLogEvent, 1)},
		Publisher: &pubrec.Publisher{},
	})
	sess := session("org-1", []string{"runners.read"}) // no logs.read
	srv := newServer(h, map[string]core.Session{sess.ID: sess})

	rr := httptest.NewRecorder()
	srv.ServeHTTP(rr, newRequest("org-1", "rnr-1", "exe-1", "", &sess))

	if rr.Code != http.StatusForbidden {
		t.Errorf("status=%d want 403", rr.Code)
	}
}

func TestHandler_StreamsLiveLines(t *testing.T) {
	ch := make(chan msg.ExecutionLogEvent, 4)
	pub := &pubrec.Publisher{}
	h := NewHandler(HandlerDeps{
		Broker:    &stubBroker{ch: ch},
		Publisher: pub,
		Runs:      stubRunDaemon{},
	})
	h.keepalive = time.Hour // disable keepalive frames in this test
	sess := session("org-1", []string{"logs.read"})
	srv := newServer(h, map[string]core.Session{sess.ID: sess})

	// httptest.NewRecorder doesn't implement http.Flusher; spin a real server.
	tsrv := httptest.NewServer(srv)
	defer tsrv.Close()

	go func() {
		ch <- logEvent("exe-1", 0, "stdout", "hello")
		time.Sleep(20 * time.Millisecond)
		ch <- logEvent("exe-1", 1, "stderr", "bye")
	}()

	req, _ := http.NewRequest(http.MethodGet, tsrv.URL+"/api/v1/orgs/org-1/runners/rnr-1/runs/exe-1/logs/stream", nil)
	req.AddCookie(&http.Cookie{Name: "runwisp_session", Value: sess.ID})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	defer resp.Body.Close()
	if resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Errorf("content-type=%q", resp.Header.Get("Content-Type"))
	}

	frames := readSSEEvents(t, resp.Body, 2)
	if len(frames) != 2 {
		t.Fatalf("frames=%d", len(frames))
	}
	if len(frames[0].Lines) != 1 || frames[0].Lines[0].N != 0 || frames[0].Lines[0].Text != "hello" {
		t.Errorf("frame0 = %+v", frames[0])
	}
	if len(frames[1].Lines) != 1 || frames[1].Lines[0].Stream != "stderr" || frames[1].Lines[0].Text != "bye" {
		t.Errorf("frame1 = %+v", frames[1])
	}

	// Verify log.listen was published first, for the daemon that has the run.
	calls := pub.Events()
	if len(calls) < 1 || calls[0].Topic != msg.TopicLogListen("org-1", "rnr-1") {
		t.Fatalf("first publish = %+v", calls)
	}
	cmd, _ := calls[0].Payload.(msg.LogListenCmd)
	if want := (msg.RunDaemon{ConnectionID: "conn-1", Fingerprint: "fp-1"}); cmd.Daemon != want {
		t.Errorf("listen daemon = %+v, want %+v", cmd.Daemon, want)
	}
}

func TestHandler_TerminalUpdateEndsStream(t *testing.T) {
	ch := make(chan msg.ExecutionLogEvent, 4)
	pub := &pubrec.Publisher{}
	updates := newFakeSub()
	h := NewHandler(HandlerDeps{
		Broker:    &stubBroker{ch: ch},
		Publisher: pub,
		Updates:   updates,
	})
	h.keepalive = time.Hour
	sess := session("org-1", []string{"logs.read"})
	srv := newServer(h, map[string]core.Session{sess.ID: sess})
	tsrv := httptest.NewServer(srv)
	defer tsrv.Close()

	go func() {
		ch <- logEvent("exe-1", 0, "stdout", "live")
		// Wait until the handler is in its live loop, then finish the run.
		time.Sleep(50 * time.Millisecond)
		updates.deliverUpdate(msg.TopicExecutionUpdate("org-1", "exe-1"), msg.ExecutionUpdateEvent{
			OrgID: "org-1", ExecutionID: "exe-1", Status: "ok",
		})
	}()

	req, _ := http.NewRequest(http.MethodGet, tsrv.URL+"/api/v1/orgs/org-1/runners/rnr-1/runs/exe-1/logs/stream", nil)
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
	if frames[0].Final || len(frames[0].Lines) != 1 {
		t.Errorf("frame0 = %+v", frames[0])
	}
	if !frames[1].Final || len(frames[1].Lines) != 0 {
		t.Errorf("terminal frame = %+v", frames[1])
	}

	// The final frame is flushed before the handler publishes the stop, so
	// drain to EOF (the body only closes once the handler and its defers
	// returned) before asserting on the publish log.
	_, _ = io.Copy(io.Discard, resp.Body)
	calls := pub.Events()
	if len(calls) < 2 || calls[len(calls)-1].Topic != msg.TopicLogStop("org-1", "rnr-1") {
		t.Errorf("expected trailing log.stop, calls=%+v", calls)
	}
}

func TestHandler_TerminalUpdateWaitsForTail(t *testing.T) {
	// The terminal update can overtake the last log lines (separate
	// subscriptions); a tail landing just after it must still reach the viewer.
	ch := make(chan msg.ExecutionLogEvent, 4)
	updates := newFakeSub()
	h := NewHandler(HandlerDeps{
		Broker:    &stubBroker{ch: ch},
		Publisher: &pubrec.Publisher{},
		Updates:   updates,
	})
	h.keepalive = time.Hour
	sess := session("org-1", []string{"logs.read"})
	tsrv := httptest.NewServer(newServer(h, map[string]core.Session{sess.ID: sess}))
	defer tsrv.Close()

	go func() {
		ch <- logEvent("exe-1", 0, "stdout", "hello")
		time.Sleep(50 * time.Millisecond)
		updates.deliverUpdate(msg.TopicExecutionUpdate("org-1", "exe-1"), msg.ExecutionUpdateEvent{
			OrgID: "org-1", ExecutionID: "exe-1", Status: "ok",
		})
		time.Sleep(20 * time.Millisecond)
		ch <- logEvent("exe-1", 1, "stdout", "done")
	}()

	req, _ := http.NewRequest(http.MethodGet, tsrv.URL+"/api/v1/orgs/org-1/runners/rnr-1/runs/exe-1/logs/stream", nil)
	req.AddCookie(&http.Cookie{Name: "runwisp_session", Value: sess.ID})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	defer resp.Body.Close()

	frames := readSSEEvents(t, resp.Body, 3)
	if len(frames) != 3 {
		t.Fatalf("frames=%d", len(frames))
	}
	if len(frames[1].Lines) != 1 || frames[1].Lines[0].Text != "done" {
		t.Errorf("tail frame = %+v", frames[1])
	}
	if !frames[2].Final {
		t.Errorf("terminal frame = %+v", frames[2])
	}
}

func TestHandler_AlreadyTerminalGuardSkipsListen(t *testing.T) {
	pub := &pubrec.Publisher{}
	h := NewHandler(HandlerDeps{
		Broker:    &stubBroker{ch: make(chan msg.ExecutionLogEvent, 1)},
		Publisher: pub,
		Status:    &stubStatus{status: domain.ExecutionStatusOK},
	})
	h.keepalive = time.Hour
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

	frames := readSSEEvents(t, resp.Body, 1)
	if len(frames) != 1 || !frames[0].Final {
		t.Fatalf("frames=%+v", frames)
	}

	// No listen (and therefore no stop) should ever reach Hub.
	for _, c := range pub.Events() {
		if c.Topic == msg.TopicLogListen("org-1", "rnr-1") {
			t.Errorf("unexpected log.listen publish for terminal run")
		}
	}
}

func TestHandler_PublishesLogStopOnClientDisconnect(t *testing.T) {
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

	// Push one line so the handler proves it's in the live loop,
	// then cancel the request to simulate the client closing the tab.
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet,
		tsrv.URL+"/api/v1/orgs/org-1/runners/rnr-1/runs/exe-1/logs/stream", nil)
	req.AddCookie(&http.Cookie{Name: "runwisp_session", Value: sess.ID})

	go func() {
		ch <- logEvent("exe-1", 0, "stdout", "live")
	}()

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	frames := readSSEEvents(t, resp.Body, 1)
	if len(frames) != 1 || len(frames[0].Lines) != 1 || frames[0].Lines[0].Text != "live" {
		t.Fatalf("frames=%+v", frames)
	}
	cancel()
	_ = resp.Body.Close()

	// Wait for the server-side defer to fire. Poll briefly so the assertion
	// is deterministic without sleeping for a fixed duration.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(pub.Events()) >= 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	calls := pub.Events()
	if len(calls) < 2 {
		t.Fatalf("want at least 2 publishes after disconnect, got %d", len(calls))
	}
	if calls[len(calls)-1].Topic != msg.TopicLogStop("org-1", "rnr-1") {
		t.Errorf("last publish = %q, want log.stop", calls[len(calls)-1].Topic)
	}
}
