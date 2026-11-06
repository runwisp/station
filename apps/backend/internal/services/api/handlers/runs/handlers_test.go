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

func TestDispatchMissingPermissionReturns403(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "tasks.read") // tasks.run.start required
	h.seedRunner("org-1", "r")
	h.seedTask("org-1", "r", "t")
	res := do(t, c, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/runners/r/tasks/t/dispatch", "{}", nil)
	defer res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", res.StatusCode)
	}
}

// Input values need tasks.run.inputs; without it a run starts on defaults.
func TestDispatchInputValuesNeedInputsPermission(t *testing.T) {
	h := newHarness(t)
	h.seedRunner("org-1", "r")
	h.seedTask("org-1", "r", "t")
	store, _, _ := h.repo.Open(context.Background(), "org-1")
	fr := store.(*fakeRepo)
	fr.s.mu.Lock()
	task := fr.s.tasks["t"]
	task.InputDefinition = domain.InputDefinition{"k": {}}
	fr.s.tasks["t"] = task
	fr.s.mu.Unlock()
	url := h.srv.URL + "/api/v1/orgs/org-1/runners/r/tasks/t/dispatch"
	withInputs := testutil.MustJSON(t, map[string]any{"inputValues": map[string]string{"k": "v"}})

	for _, c := range []struct {
		name  string
		perms []string
		body  string
		want  int
	}{
		{"defaults", []string{"tasks.run.start"}, "{}", http.StatusAccepted},
		{"inputs without permission", []string{"tasks.run.start"}, withInputs, http.StatusForbidden},
		{"inputs with permission", []string{"tasks.run.start", "tasks.run.inputs"}, withInputs, http.StatusAccepted},
		{"inputs via task grant", []string{"tasks.run.start", "tasks.[t].run.inputs"}, withInputs, http.StatusAccepted},
		{"inputs via runner grant", []string{"tasks.run.start", "runners.[r].tasks.run.inputs"}, withInputs, http.StatusAccepted},
	} {
		res := do(t, h.authedClient(t, "org-1", c.perms...), http.MethodPost, url, c.body, nil)
		res.Body.Close()
		if res.StatusCode != c.want {
			t.Errorf("%s: status = %d, want %d", c.name, res.StatusCode, c.want)
		}
	}
}

func TestDispatchHappyPath_PublishesEnqueueCmd(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "*")
	h.seedRunner("org-1", "r")
	h.seedTask("org-1", "r", "t")
	store, _, _ := h.repo.Open(context.Background(), "org-1")
	fr := store.(*fakeRepo)
	fr.s.mu.Lock()
	task := fr.s.tasks["t"]
	task.InputDefinition = domain.InputDefinition{"k": {}}
	fr.s.tasks["t"] = task
	fr.s.mu.Unlock()

	body := testutil.MustJSON(t, map[string]any{
		"inputValues": map[string]string{"k": "v"},
		"priority":    7,
	})
	res := do(t, c, http.MethodPost,
		h.srv.URL+"/api/v1/orgs/org-1/runners/r/tasks/t/dispatch",
		body, map[string]string{"Idempotency-Key": "abc-123"})
	defer res.Body.Close()
	if res.StatusCode != http.StatusAccepted {
		t.Fatalf("status = %d, want 202", res.StatusCode)
	}
	if len(h.pub.enqueues) != 1 {
		t.Fatalf("enqueues=%d, want 1", len(h.pub.enqueues))
	}
	got := h.pub.enqueues[0]
	if got.OrgID != "org-1" || got.TaskID != "t" || got.TriggeredBy != "manual" {
		t.Errorf("payload identity: %+v", got)
	}
	if got.IdempotencyKey != "abc-123" {
		t.Errorf("idempotency lost: %q", got.IdempotencyKey)
	}
	if got.Priority != 7 {
		t.Errorf("priority=%d", got.Priority)
	}
	if v, ok := got.InputValues["k"]; !ok || v != "v" {
		t.Errorf("inputValues lost: %+v", got.InputValues)
	}
	// The response carries the pre-minted execution ID, and it matches the
	// one shipped to the scheduler: that's what lets the dash navigate.
	var out struct {
		Accepted    bool   `json:"accepted"`
		ExecutionID string `json:"runId"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if !out.Accepted {
		t.Error("accepted=false")
	}
	if out.ExecutionID == "" || out.ExecutionID != got.ExecutionID {
		t.Errorf("executionId mismatch: body=%q cmd=%q", out.ExecutionID, got.ExecutionID)
	}
}

func TestDispatchMissingRunnerReturns404(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "*")
	res := do(t, c, http.MethodPost,
		h.srv.URL+"/api/v1/orgs/org-1/runners/missing/tasks/t/dispatch", "{}", nil)
	defer res.Body.Close()
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", res.StatusCode)
	}
	if len(h.pub.enqueues) != 0 {
		t.Errorf("expected no publish on missing runner, got %d", len(h.pub.enqueues))
	}
}

func TestDispatchMissingTaskReturns404(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "*")
	h.seedRunner("org-1", "r")
	res := do(t, c, http.MethodPost,
		h.srv.URL+"/api/v1/orgs/org-1/runners/r/tasks/missing/dispatch", "{}", nil)
	defer res.Body.Close()
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", res.StatusCode)
	}
}

func TestDispatchTaskRunnerMismatchReturns400(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "*")
	h.seedRunner("org-1", "r1")
	h.seedRunner("org-1", "r2")
	h.seedTask("org-1", "r2", "t") // task belongs to r2, not r1
	res := do(t, c, http.MethodPost,
		h.srv.URL+"/api/v1/orgs/org-1/runners/r1/tasks/t/dispatch", "{}", nil)
	defer res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", res.StatusCode)
	}
}

func TestDispatchPublishFailureReturns500(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "*")
	h.seedRunner("org-1", "r")
	h.seedTask("org-1", "r", "t")
	h.pub.enqErr = errors.New("event bus down")
	res := do(t, c, http.MethodPost,
		h.srv.URL+"/api/v1/orgs/org-1/runners/r/tasks/t/dispatch", "{}", nil)
	defer res.Body.Close()
	if res.StatusCode < 500 {
		t.Fatalf("status = %d, want 5xx", res.StatusCode)
	}
}
