package runshandlers_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/testutil"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/config"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/services/api/dispatchmgmt"
	"github.com/runwisp/station-backend/internal/services/api/router"
)

// ---------- harness ----------

type harness struct {
	srv      *httptest.Server
	sessions *testutil.Sessions
	repo     *fakeRepoFor
	pub      *fakePublisher
	reg      *fakeRegistry
	events   *fakeEvents
	replay   *stubReplayer
	search   *stubSearcher
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	sessions := testutil.NewSessions(nil)
	repo := newFakeRepoFor()
	pub := &fakePublisher{}
	reg := newFakeRegistry()
	events := &fakeEvents{}
	replay := &stubReplayer{}
	search := &stubSearcher{}

	svc := dispatchmgmt.New(dispatchmgmt.Deps{
		Repo:      repo,
		Publisher: pub,
		Events:    events,
		Clock:     timex.System(),
	})

	cfg := config.APIConfig{}
	cfg.Auth = config.AuthConfig{CookieName: "runwisp_session"}
	mux, _ := router.New(router.Deps{
		Sessions:     sessions,
		APITokens:    tokenAuth{},
		DispatchMgmt: svc,
		LogReplay:    replay,
		LogSearch:    search,
		Registry:     reg,
	}, cfg)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &harness{srv: srv, sessions: sessions, repo: repo, pub: pub, reg: reg, events: events, replay: replay, search: search}
}

func (h *harness) authedClient(t *testing.T, orgID string, perms ...string) *http.Client {
	t.Helper()
	sessID := "test-session-" + orgID + "-" + strings.Join(perms, ",")
	h.sessions.Put(core.Session{
		ID:          sessID,
		UserID:      "user-1",
		ActiveOrgID: orgID,
		Permissions: perms,
		ExpiresAt:   time.Now().Add(time.Hour),
	})
	jar, _ := cookiejar.New(nil)
	u, _ := url.Parse(h.srv.URL)
	jar.SetCookies(u, []*http.Cookie{{Name: "runwisp_session", Value: sessID, Path: "/"}})
	return &http.Client{Jar: jar}
}

func (h *harness) seedRunner(orgID, runnerID string) {
	store, _, _ := h.repo.Open(context.Background(), orgID)
	r := store.(*fakeRepo)
	r.s.mu.Lock()
	r.s.runners[runnerID] = domain.Runner{ID: runnerID, Enabled: true}
	r.s.mu.Unlock()
}

func (h *harness) seedTask(orgID, runnerID, taskID string) {
	store, _, _ := h.repo.Open(context.Background(), orgID)
	r := store.(*fakeRepo)
	r.s.mu.Lock()
	r.s.tasks[taskID] = domain.Task{ID: taskID, RunnerID: runnerID, Enabled: true}
	r.s.mu.Unlock()
}

func (h *harness) seedExecution(orgID string, e domain.Execution) {
	store, _, _ := h.repo.Open(context.Background(), orgID)
	r := store.(*fakeRepo)
	r.s.mu.Lock()
	r.s.executions[e.ID] = e
	r.s.mu.Unlock()
}

func (h *harness) seedEvents(orgID, executionID string, evs ...domain.ExecutionEvent) {
	store, _, _ := h.repo.Open(context.Background(), orgID)
	r := store.(*fakeRepo)
	r.s.mu.Lock()
	r.s.events[executionID] = append(r.s.events[executionID], evs...)
	r.s.mu.Unlock()
}

// tokenAuth accepts one API token, created by user "token-owner".
type tokenAuth struct{}

const testAPIToken = "rwapi_test"

func (tokenAuth) AuthenticateAPIToken(_ context.Context, tok string) (core.Session, bool, error) {
	if tok != testAPIToken {
		return core.Session{}, false, nil
	}
	return core.Session{ID: "apikey:tok-1", UserID: "token-owner", ActiveOrgID: "org-1", Permissions: []string{"tasks.run"}, APIToken: true}, true, nil
}

// ---------- helpers ----------

func do(t *testing.T, c *http.Client, method, urlStr, body string, headers map[string]string) *http.Response {
	t.Helper()
	var rdr *strings.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	var req *http.Request
	var err error
	if rdr != nil {
		req, err = http.NewRequest(method, urlStr, rdr)
		req.Header.Set("Content-Type", "application/json")
	} else {
		req, err = http.NewRequest(method, urlStr, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// ---------- dispatch tests ----------

func TestDispatchUnauthenticatedReturns401(t *testing.T) {
	h := newHarness(t)
	res, err := http.Post(h.srv.URL+"/api/v1/orgs/org-1/runners/r/tasks/t/dispatch", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", res.StatusCode)
	}
}

