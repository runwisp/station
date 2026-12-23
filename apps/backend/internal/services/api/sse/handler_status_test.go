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
	"github.com/runwisp/station-backend/internal/testutil/pubrec"
)

// ------------------------------------------------------------------
// Status frame sequences
// ------------------------------------------------------------------

func TestHandler_StatusFrames_TerminalReplay(t *testing.T) {
	// Already-terminal execution: the only status frame is `terminal`, then a
	// final log frame: no listen, no waiting-for-daemon.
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
		Publisher: &pubrec.Publisher{},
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
		Publisher: &pubrec.Publisher{},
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
		Publisher: &pubrec.Publisher{},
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
		Publisher: &pubrec.Publisher{},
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
		Publisher: &pubrec.Publisher{},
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

func TestHandler_StatusFrames_KeepaliveTerminalBackstop(t *testing.T) {
	// The lossy best-effort terminal event was missed (instant task finished
	// before terminalCh wired, or a drop after going live). The keepalive tick
	// re-reads the status; once terminal it emits the terminal+final pair and
	// closes the stream: no manual refresh, no forever-spinning heartbeats.
	// Status reads non-terminal first (clears the already-terminal guard)
	// then terminal on the keepalive read.
	rp := &stubReplay{page: logreplay.Page{}} // empty, non-final: proceed to live tail
	h := NewHandler(HandlerDeps{
		Broker:    &stubBroker{ch: make(chan msg.ExecutionLogEvent, 1)},
		Publisher: &pubrec.Publisher{},
		Replay:    rp,
		Status: &stubStatusSeq{statuses: []domain.ExecutionStatus{
			domain.ExecutionStatusRunning, // already-terminal guard read
			domain.ExecutionStatusOK,      // keepalive backstop read
		}},
	})
	h.keepalive = 10 * time.Millisecond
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

	states, frames := readSSECombined(t, resp.Body, 8)
	if len(states) == 0 || states[len(states)-1] != statusTerminal {
		t.Fatalf("states=%v want last terminal", states)
	}
	foundFinal := false
	for _, f := range frames {
		if f.Final {
			foundFinal = true
		}
	}
	if !foundFinal {
		t.Fatalf("frames=%+v want a final log frame", frames)
	}
}

func TestStatusFrame_NamedEventShape(t *testing.T) {
	// A status frame must be a named `event: status` frame so the dash's log
	// parser never confuses it with a log `data:` frame.
	var buf strings.Builder
	rec := &flushRecorder{w: &buf}
	if !NewHandler(HandlerDeps{}).writeStatus(rec, rec, "exe-1", statusLive, "detail") {
		t.Fatal("writeStatus returned false")
	}
	out := buf.String()
	if !strings.HasPrefix(out, "event: status\ndata: ") {
		t.Fatalf("frame missing named event prefix: %q", out)
	}
	var f statusFrame
	dataLine := strings.TrimSuffix(strings.TrimPrefix(out, "event: status\ndata: "), "\n\n")
	if err := json.Unmarshal([]byte(dataLine), &f); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if f.ExecutionID != "exe-1" || f.State != statusLive || f.Detail != "detail" || f.Ts == 0 {
		t.Errorf("frame=%+v", f)
	}
}

func TestSSEFrame_KeepaliveShape(t *testing.T) {
	// The dash drops frames with an empty lines array and final=false: make
	// sure the keepalive marshals that exact shape (lines always an array).
	body, err := json.Marshal(sseFrame{ExecutionID: "exe-1", Lines: []msg.LogLine{}})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	lines, ok := got["lines"].([]any)
	if !ok || len(lines) != 0 {
		t.Errorf("lines=%v want empty array", got["lines"])
	}
	if got["final"] != false {
		t.Errorf("final=%v want false", got["final"])
	}
}
