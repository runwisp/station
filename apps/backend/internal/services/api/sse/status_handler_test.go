package sse

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/config"
	"github.com/runwisp/station-backend/internal/rbac"
	"github.com/runwisp/station-backend/internal/testutil"
)

// statusStubBroker hands out a single channel the test controls.
type statusStubBroker struct {
	ch chan msg.ServiceStatusEvent
}

func (b *statusStubBroker) Subscribe(_ string) (<-chan msg.ServiceStatusEvent, func()) {
	return b.ch, func() {}
}

func newStatusServer(h *ServiceStatusHandler, sessions map[string]core.Session) http.Handler {
	store := testutil.NewSessions(sessions)
	mux := chi.NewRouter()
	mux.Use(middleware.Auth(store, config.AuthConfig{CookieName: "runwisp_session"}))
	mux.Get("/api/v1/orgs/{orgId}/tasks/{taskId}/service/status/stream", h.ServeHTTP)
	return mux
}

func statusRequest(orgID, taskID string, sess *core.Session) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/api/v1/orgs/"+orgID+"/tasks/"+taskID+"/service/status/stream", nil)
	if sess != nil {
		req.AddCookie(&http.Cookie{Name: "runwisp_session", Value: sess.ID})
	}
	return req
}

func TestServiceStatusHandler_RejectsUnauthenticated(t *testing.T) {
	h := NewServiceStatusHandler(&statusStubBroker{ch: make(chan msg.ServiceStatusEvent, 1)}, nil, nil)
	srv := newStatusServer(h, map[string]core.Session{})
	rr := httptest.NewRecorder()
	srv.ServeHTTP(rr, statusRequest("org-1", "task-1", nil))
	if rr.Code != http.StatusUnauthorized {
		t.Errorf("status=%d want 401", rr.Code)
	}
}

func TestServiceStatusHandler_RejectsMissingPermission(t *testing.T) {
	h := NewServiceStatusHandler(&statusStubBroker{ch: make(chan msg.ServiceStatusEvent, 1)}, nil, nil)
	sess := session("org-1", []string{"runners.read"}) // no tasks.read
	srv := newStatusServer(h, map[string]core.Session{sess.ID: sess})
	rr := httptest.NewRecorder()
	srv.ServeHTTP(rr, statusRequest("org-1", "task-1", &sess))
	if rr.Code != http.StatusForbidden {
		t.Errorf("status=%d want 403", rr.Code)
	}
}

func TestServiceStatusHandler_FiltersToRequestedTask(t *testing.T) {
	ch := make(chan msg.ServiceStatusEvent, 4)
	h := NewServiceStatusHandler(&statusStubBroker{ch: ch}, nil, nil)
	h.keepalive = time.Hour // no keepalive noise
	sess := session("org-1", []string{"tasks.read"})
	srv := newStatusServer(h, map[string]core.Session{sess.ID: sess})
	tsrv := httptest.NewServer(srv)
	defer tsrv.Close()

	go func() {
		// A different task's frame must be skipped; the watched one delivered.
		ch <- msg.ServiceStatusEvent{OrgID: "org-1", TaskID: "other", State: "running"}
		time.Sleep(20 * time.Millisecond)
		ch <- msg.ServiceStatusEvent{OrgID: "org-1", TaskID: "task-1", State: "degraded", RunningInstances: 1, DesiredInstances: 2}
	}()

	req, _ := http.NewRequest(http.MethodGet, tsrv.URL+"/api/v1/orgs/org-1/tasks/task-1/service/status/stream", nil)
	req.AddCookie(&http.Cookie{Name: "runwisp_session", Value: sess.ID})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	defer resp.Body.Close()
	if resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Errorf("content-type=%q", resp.Header.Get("Content-Type"))
	}

	ev := readFirstStatusFrame(t, resp.Body)
	if ev.TaskID != "task-1" || ev.State != "degraded" || ev.RunningInstances != 1 || ev.DesiredInstances != 2 {
		t.Fatalf("frame=%+v want the watched task's degraded snapshot", ev)
	}
}

// stubResolver maps a fixed station ULID to the daemon-reported key.
type stubResolver struct {
	wantTaskID string
	key        string
}

func (r *stubResolver) ServiceTaskKey(_ context.Context, _, taskID string) (string, error) {
	if taskID != r.wantTaskID {
		return "", errStubResolveMiss
	}
	return r.key, nil
}

func (r *stubResolver) TaskRunnerID(_ context.Context, _, taskID string) (string, error) {
	if taskID != r.wantTaskID {
		return "", errStubResolveMiss
	}
	return "runner-1", nil
}

var errStubResolveMiss = errors.New("unexpected task id")

// A TOML-synced service reports status under its bare name while the URL carries
// the station ULID. The resolver bridges the two, and the outgoing frame is
// restamped back to the ULID the dashboard seeded from.
func TestServiceStatusHandler_ResolvesNameToTaskID(t *testing.T) {
	ch := make(chan msg.ServiceStatusEvent, 4)
	resolver := &stubResolver{wantTaskID: "task-ulid", key: "web"}
	h := NewServiceStatusHandler(&statusStubBroker{ch: ch}, resolver, nil)
	h.keepalive = time.Hour
	sess := session("org-1", []string{"tasks.read"})
	srv := newStatusServer(h, map[string]core.Session{sess.ID: sess})
	tsrv := httptest.NewServer(srv)
	defer tsrv.Close()

	go func() {
		// The station ULID never appears on the wire; only the daemon key "web" does.
		ch <- msg.ServiceStatusEvent{OrgID: "org-1", RunnerID: "runner-1", TaskID: "task-ulid", State: "stale"}
		// Another runner's service with the same bare name must not leak in.
		ch <- msg.ServiceStatusEvent{OrgID: "org-1", RunnerID: "runner-2", TaskID: "web", State: "fatal"}
		time.Sleep(20 * time.Millisecond)
		ch <- msg.ServiceStatusEvent{OrgID: "org-1", RunnerID: "runner-1", TaskID: "web", State: "running", RunningInstances: 2, DesiredInstances: 2}
	}()

	req, _ := http.NewRequest(http.MethodGet, tsrv.URL+"/api/v1/orgs/org-1/tasks/task-ulid/service/status/stream", nil)
	req.AddCookie(&http.Cookie{Name: "runwisp_session", Value: sess.ID})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	defer resp.Body.Close()

	ev := readFirstStatusFrame(t, resp.Body)
	if ev.TaskID != "task-ulid" || ev.State != "running" || ev.RunningInstances != 2 {
		t.Fatalf("frame=%+v want the daemon-key frame restamped to the station ULID", ev)
	}
}

// readFirstStatusFrame returns the first `data:` JSON frame, skipping comments.
func readFirstStatusFrame(t *testing.T, body interface{ Read([]byte) (int, error) }) msg.ServiceStatusEvent {
	t.Helper()
	scanner := bufio.NewScanner(body)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var ev msg.ServiceStatusEvent
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ev); err != nil {
			t.Fatalf("unmarshal %q: %v", line, err)
		}
		return ev
	}
	t.Fatal("no data frame received")
	return msg.ServiceStatusEvent{}
}

// The stream must accept the same task- and runner-scoped grants as the
// snapshot GET, or a member scoped to one service sees its status but never
// its live updates.
func TestServiceStatusHandler_AcceptsScopedGrants(t *testing.T) {
	for _, grant := range []string{"tasks.[task-ulid].read", rbac.RunnerTaskPermission("runner-1", "tasks.read")} {
		h := NewServiceStatusHandler(&statusStubBroker{ch: make(chan msg.ServiceStatusEvent)}, &stubResolver{wantTaskID: "task-ulid", key: "web"}, nil)
		sess := session("org-1", []string{grant})
		tsrv := httptest.NewServer(newStatusServer(h, map[string]core.Session{sess.ID: sess}))
		req, _ := http.NewRequest(http.MethodGet, tsrv.URL+"/api/v1/orgs/org-1/tasks/task-ulid/service/status/stream", nil)
		req.AddCookie(&http.Cookie{Name: "runwisp_session", Value: sess.ID})
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s: Do: %v", grant, err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Errorf("%s: status=%d want 200", grant, resp.StatusCode)
		}
		resp.Body.Close()
		tsrv.Close()
	}
}
