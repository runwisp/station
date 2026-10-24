package sse

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/config"
	"github.com/runwisp/station-backend/internal/services/api/logreplay"
)

// recPublisher captures publishes for assertions.
type recPublisher struct {
	mu    sync.Mutex
	calls []recPub
}

type recPub struct {
	topic   string
	payload any
}

func (p *recPublisher) Publish(_ context.Context, topic string, payload any) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = append(p.calls, recPub{topic: topic, payload: payload})
	return nil
}

func (p *recPublisher) snapshot() []recPub {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]recPub, len(p.calls))
	copy(out, p.calls)
	return out
}

// stubBroker hands out a single channel the test controls.
type stubBroker struct {
	ch chan msg.ExecutionLogEvent
}

func (b *stubBroker) Subscribe(_ string) (<-chan msg.ExecutionLogEvent, func()) {
	return b.ch, func() { /* close handled by test */ }
}

// stubReplay returns a canned page (or an error) for the handler.
type stubReplay struct {
	mu     sync.Mutex
	page   logreplay.Page
	err    error
	called int
	inputs []logreplay.Input
}

func (s *stubReplay) Replay(_ context.Context, in logreplay.Input) (logreplay.Page, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.called++
	s.inputs = append(s.inputs, in)
	return s.page, s.err
}

// stubStatus returns a canned execution status.
type stubStatus struct {
	status domain.ExecutionStatus
	err    error
}

func (s *stubStatus) ExecutionStatus(context.Context, string, string, string) (domain.ExecutionStatus, error) {
	return s.status, s.err
}

// ------------------------------------------------------------------
// Test helpers
// ------------------------------------------------------------------

// realSessionStore is a tiny adapter that satisfies core.SessionStore so
// we can lean on middleware.Auth for context injection.
type realSessionStore struct{ sessions map[string]core.Session }

func (s *realSessionStore) Create(context.Context, domain.User, string, string, string, []string) (string, error) {
	return "", nil
}

func (s *realSessionStore) Lookup(_ context.Context, id string) (core.Session, bool, error) {
	v, ok := s.sessions[id]
	return v, ok, nil
}

func (s *realSessionStore) Revoke(context.Context, string) error { return nil }

func (s *realSessionStore) RevokeAllForUser(context.Context, string) error { return nil }

func (s *realSessionStore) RefreshPermissions(context.Context, string, []string) error {
	return nil
}

func (s *realSessionStore) RefreshPermissionsForOrg(context.Context, string, string, []string) error {
	return nil
}

func (s *realSessionStore) UpdateActiveOrg(context.Context, string, string, []string) error {
	return nil
}

func newServer(h *Handler, sessions map[string]core.Session) http.Handler {
	store := &realSessionStore{sessions: sessions}
	mux := chi.NewRouter()
	mux.Use(middleware.Auth(store, config.AuthConfig{CookieName: "runwisp_session"}))
	mux.Get("/api/v1/orgs/{orgId}/runners/{runnerId}/runs/{runId}/logs/stream", h.ServeHTTP)
	return mux
}

func session(orgID string, perms []string) core.Session {
	return core.Session{
		ID:          "u1.s1",
		UserID:      "u1",
		ActiveOrgID: orgID,
		Permissions: perms,
		ExpiresAt:   time.Now().Add(time.Hour),
	}
}

func newRequest(orgID, runnerID, executionID, fromLine string, sess *core.Session) *http.Request {
	url := "/api/v1/orgs/" + orgID + "/runners/" + runnerID + "/runs/" + executionID + "/logs/stream"
	if fromLine != "" {
		url += "?fromLine=" + fromLine
	}
	req := httptest.NewRequest(http.MethodGet, url, nil)
	if sess != nil {
		req.AddCookie(&http.Cookie{Name: "runwisp_session", Value: sess.ID})
	}
	return req
}

// readSSEEvents reads the streaming response and returns parsed log JSON
// frames (ignores comments, empty lines, and named `event: status` frames).
// Stops when the writer is closed or after maxFrames log frames.
func readSSEEvents(t *testing.T, body io.Reader, maxFrames int) []sseFrame {
	t.Helper()
	scanner := bufio.NewScanner(body)
	var frames []sseFrame
	var statusNext bool
	for scanner.Scan() {
		line := scanner.Text()
		if line == "event: status" {
			statusNext = true
			continue
		}
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		if statusNext {
			// Skip the status frame's data line; it is not a log frame.
			statusNext = false
			continue
		}
		var f sseFrame
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &f); err != nil {
			t.Fatalf("unmarshal frame %q: %v", line, err)
		}
		frames = append(frames, f)
		if len(frames) >= maxFrames {
			break
		}
	}
	return frames
}

