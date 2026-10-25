package sse

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/services/api/logreplay"
)

// ------------------------------------------------------------------
// Status frame sequences
// ------------------------------------------------------------------

func TestHandler_StatusFrames_TerminalReplay(t *testing.T) {
	// Already-terminal execution: the only status frame is `terminal`, then a
	// final log frame: no listen, no waiting-for-daemon.
	pub := &recPublisher{}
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

	states := readSSEStatus(t, resp.Body, 1)
	if len(states) != 1 || states[0] != statusTerminal {
		t.Fatalf("states=%v want [terminal]", states)
	}
}

func TestHandler_StatusFrames_LiveSequence(t *testing.T) {
	// Live execution: viewer-attached, waiting-for-daemon, then live (on the
	// first line), then heartbeat (on keepalive).
	ch := make(chan msg.ExecutionLogEvent, 4)
	h := NewHandler(HandlerDeps{
		Broker:    &stubBroker{ch: ch},
		Publisher: &recPublisher{},
	})
	h.keepalive = 30 * time.Millisecond
	sess := session("org-1", []string{"logs.read"})
	srv := newServer(h, map[string]core.Session{sess.ID: sess})
	tsrv := httptest.NewServer(srv)
	defer tsrv.Close()

	go func() {
		time.Sleep(15 * time.Millisecond)
		ch <- logEvent("exe-1", 0, "stdout", "live")
	}()

	req, _ := http.NewRequest(http.MethodGet, tsrv.URL+"/api/v1/orgs/org-1/runners/rnr-1/runs/exe-1/logs/stream", nil)
	req.AddCookie(&http.Cookie{Name: "runwisp_session", Value: sess.ID})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	defer resp.Body.Close()

	states := readSSEStatus(t, resp.Body, 4)
	// No replay wired, so the sequence is: viewer-attached, waiting-for-daemon,
	// live, heartbeat.
	want := []string{statusViewerAttached, statusWaitingForDaemon, statusLive, statusHeartbeat}
	if len(states) < 4 {
		t.Fatalf("states=%v want at least %v", states, want)
	}
	for i, w := range want {
		if states[i] != w {
			t.Fatalf("states=%v want prefix %v", states, want)
		}
	}
}

func TestHandler_StatusFrames_ReplayTimeout(t *testing.T) {
	// Replay returns ErrNoReply (runner silent): replay-started then
	// replay-timeout. NO waiting-for-daemon after it: clients render the
	// latest status frame, so it would bury the warning (and its Retry
	// button). The stream still proceeds to the live tail: the first live
	// line flips straight to `live`.
	ch := make(chan msg.ExecutionLogEvent, 1)
	rp := &stubReplay{err: logreplay.ErrNoReply}
	h := NewHandler(HandlerDeps{
		Broker:    &stubBroker{ch: ch},
		Publisher: &recPublisher{},
		Replay:    rp,
	})
	h.keepalive = time.Hour
	sess := session("org-1", []string{"logs.read"})
	srv := newServer(h, map[string]core.Session{sess.ID: sess})
	tsrv := httptest.NewServer(srv)
	defer tsrv.Close()

	go func() {
		time.Sleep(15 * time.Millisecond)
		ch <- logEvent("exe-1", 0, "stdout", "live")
	}()

	req, _ := http.NewRequest(http.MethodGet, tsrv.URL+"/api/v1/orgs/org-1/runners/rnr-1/runs/exe-1/logs/stream", nil)
	req.AddCookie(&http.Cookie{Name: "runwisp_session", Value: sess.ID})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	defer resp.Body.Close()

	states := readSSEStatus(t, resp.Body, 4)
	want := []string{statusViewerAttached, statusReplayStarted, statusReplayTimeout, statusLive}
	if len(states) < 4 {
		t.Fatalf("states=%v want %v", states, want)
	}
	for i, w := range want {
		if states[i] != w {
			t.Fatalf("states=%v want prefix %v", states, want)
		}
	}
}

func TestHandler_StatusFrames_ReplayFinalTerminal(t *testing.T) {
	// Replay returns a final page: replay-started then terminal.
	rp := &stubReplay{
		page: logreplay.Page{
			Lines: []msg.LogLine{{N: 0, Stream: "stdout", Text: "done"}},
			Final: true,
		},
	}
	h := NewHandler(HandlerDeps{
		Broker:    &stubBroker{ch: make(chan msg.ExecutionLogEvent, 1)},
		Publisher: &recPublisher{},
		Replay:    rp,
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

	states := readSSEStatus(t, resp.Body, 3)
	want := []string{statusViewerAttached, statusReplayStarted, statusTerminal}
	if len(states) != 3 {
		t.Fatalf("states=%v want %v", states, want)
	}
	for i, w := range want {
		if states[i] != w {
			t.Fatalf("states=%v want %v", states, want)
		}
	}
}

func TestHandler_StatusFrames_ReplayFinalDistrustedWhileActive(t *testing.T) {
	// A daemon that has never heard of the execution (viewer attached before
	// the dispatch reached it) answers the replay with empty+final. The row
	// is still `pending`, so the handler must NOT end the stream as terminal:
	// it downgrades Final and proceeds to waiting-for-daemon.
	rp := &stubReplay{page: logreplay.Page{Final: true}}
	h := NewHandler(HandlerDeps{
		Broker:    &stubBroker{ch: make(chan msg.ExecutionLogEvent, 1)},
		Publisher: &recPublisher{},
		Replay:    rp,
		Status:    &stubStatus{status: domain.ExecutionStatusPending},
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

	states := readSSEStatus(t, resp.Body, 3)
	want := []string{statusViewerAttached, statusReplayStarted, statusWaitingForDaemon}
	if len(states) < 3 {
		t.Fatalf("states=%v want %v", states, want)
	}
	for i, w := range want {
		if states[i] != w {
			t.Fatalf("states=%v want %v", states, want)
		}
	}
}

func TestHandler_StatusFrames_ReplayFinalWithLinesTrustedWhileActive(t *testing.T) {
	// A near-instant task finished and the daemon's replay carries its lines
	// with Final=true, but the org DB still reads `running` (statewriter write
	// lag racing the same terminal event). A page carrying lines for THIS
	// execution can only come from the daemon that ran it, so Final is
	// authoritative: the stream must end terminal, NOT downgrade to
	// waiting-for-daemon.
	rp := &stubReplay{page: logreplay.Page{
		Lines: []msg.LogLine{{N: 0, Stream: "stdout", Text: "done"}},
		Final: true,
	}}
	h := NewHandler(HandlerDeps{
		Broker:    &stubBroker{ch: make(chan msg.ExecutionLogEvent, 1)},
		Publisher: &recPublisher{},
		Replay:    rp,
		Status:    &stubStatus{status: domain.ExecutionStatusRunning},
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

	states, frames := readSSECombined(t, resp.Body, 4)
	want := []string{statusViewerAttached, statusReplayStarted, statusTerminal}
	if len(states) != len(want) {
		t.Fatalf("states=%v want %v", states, want)
	}
	for i, w := range want {
		if states[i] != w {
			t.Fatalf("states=%v want %v", states, want)
		}
	}
	if len(frames) != 1 || !frames[0].Final || len(frames[0].Lines) != 1 || frames[0].Lines[0].Text != "done" {
		t.Fatalf("frames=%+v want one final frame carrying the line", frames)
	}
}

