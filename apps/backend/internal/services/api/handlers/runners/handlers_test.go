package runnershandlers_test

import (
	"bytes"
	"encoding/json"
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
	"github.com/runwisp/station-backend/internal/platform/secretbox"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/services/api/router"
	"github.com/runwisp/station-backend/internal/services/api/runnermgmt"
)

// ---------- harness ----------

type harness struct {
	srv      *httptest.Server
	sessions *testutil.Sessions
	repo     *fakeRepoFor
	live     *fakeLiveRegistry
	daemons  *fakeDaemons
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	sessions := testutil.NewSessions(nil)
	repo := newFakeRepoFor()
	live := newFakeLiveRegistry()
	daemons := &fakeDaemons{}
	svc := runnermgmt.New(repo, nil, live, live, nil, nil, timex.System())
	keys, err := secretbox.New(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	svc.SetTokenKeys(keys)

	cfg := config.APIConfig{}
	cfg.Auth = config.AuthConfig{CookieName: "runwisp_session"}
	mux, _ := router.New(router.Deps{
		Sessions:   sessions,
		RunnerMgmt: svc,
		Registry:   live,
		Requester:  daemons,
	}, cfg)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &harness{srv: srv, sessions: sessions, repo: repo, live: live, daemons: daemons}
}

// authedClient seeds a session and returns a cookie-bearing client.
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

// ---------- helpers ----------

func decode(t *testing.T, res *http.Response, v any) {
	t.Helper()
	defer res.Body.Close()
	if err := json.NewDecoder(res.Body).Decode(v); err != nil {
		t.Fatalf("decode: %v", err)
	}
}

func do(t *testing.T, c *http.Client, method, url, body string) *http.Response {
	t.Helper()
	var rdr *strings.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	var req *http.Request
	var err error
	if rdr != nil {
		req, err = http.NewRequest(method, url, rdr)
		req.Header.Set("Content-Type", "application/json")
	} else {
		req, err = http.NewRequest(method, url, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// ---------- tests ----------

func TestRunnersUnauthenticatedReturns401(t *testing.T) {
	h := newHarness(t)
	res, err := http.Get(h.srv.URL + "/api/v1/orgs/org-1/runners")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", res.StatusCode)
	}
}

func TestRunnersActiveOrgMismatchReturns403(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-A", "*")
	res := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-B/runners", "")
	defer res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", res.StatusCode)
	}
}

func TestRunnersMissingPermissionReturns403(t *testing.T) {
	h := newHarness(t)
	// runners.read only: POST requires runners.manage.
	c := h.authedClient(t, "org-1", "runners.read")
	body := testutil.MustJSON(t, map[string]any{"id": "r1"})
	res := do(t, c, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/runners", body)
	defer res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", res.StatusCode)
	}
}

func TestRunnersCRUDLifecycle(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "*")

	// Create
	createRes := do(t, c, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/runners",
		testutil.MustJSON(t, map[string]any{"id": "runner-a"}))
	if createRes.StatusCode != http.StatusOK {
		t.Fatalf("create status = %d", createRes.StatusCode)
	}
	var created struct {
		Runner struct {
			ID      string `json:"id"`
			Enabled bool   `json:"enabled"`
		} `json:"runner"`
	}
	decode(t, createRes, &created)
	if created.Runner.ID != "runner-a" || !created.Runner.Enabled {
		t.Fatalf("unexpected runner: %+v", created.Runner)
	}

	// List
	listRes := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/runners", "")
	if listRes.StatusCode != http.StatusOK {
		t.Fatalf("list status = %d", listRes.StatusCode)
	}
	var listed struct {
		Runners []struct{ ID string } `json:"runners"`
	}
	decode(t, listRes, &listed)
	if len(listed.Runners) != 1 || listed.Runners[0].ID != "runner-a" {
		t.Fatalf("listed = %+v", listed.Runners)
	}

	// Get
	getRes := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/runners/runner-a", "")
	if getRes.StatusCode != http.StatusOK {
		t.Fatalf("get status = %d", getRes.StatusCode)
	}
	getRes.Body.Close()

	// Patch
	patch := testutil.MustJSON(t, map[string]any{"enabled": false, "concurrencyLimit": 7})
	patchRes := do(t, c, http.MethodPatch, h.srv.URL+"/api/v1/orgs/org-1/runners/runner-a", patch)
	if patchRes.StatusCode != http.StatusOK {
		t.Fatalf("patch status = %d", patchRes.StatusCode)
	}
	var patched struct {
		Runner struct {
			Enabled          bool `json:"enabled"`
			ConcurrencyLimit *int `json:"concurrencyLimit"`
		} `json:"runner"`
	}
	decode(t, patchRes, &patched)
	if patched.Runner.Enabled || patched.Runner.ConcurrencyLimit == nil || *patched.Runner.ConcurrencyLimit != 7 {
		t.Fatalf("unexpected patched runner: %+v", patched.Runner)
	}

	// Delete
	delRes := do(t, c, http.MethodDelete, h.srv.URL+"/api/v1/orgs/org-1/runners/runner-a", "")
	if delRes.StatusCode != http.StatusNoContent {
		t.Fatalf("delete status = %d", delRes.StatusCode)
	}
	delRes.Body.Close()

	// Get after delete → 404
	gone := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/runners/runner-a", "")
	if gone.StatusCode != http.StatusNotFound {
		t.Fatalf("post-delete get status = %d, want 404", gone.StatusCode)
	}
	gone.Body.Close()
}

func TestRunnersCreateRejectsInvalidID(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "*")
	for _, id := range []string{"web prod", "web/prod", "web.prod", "ünï"} {
		res := do(t, c, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/runners",
			testutil.MustJSON(t, map[string]any{"id": id}))
		if res.StatusCode != http.StatusUnprocessableEntity {
			t.Errorf("create %q status = %d, want 422", id, res.StatusCode)
		}
		res.Body.Close()
	}
}

func TestRunnersConnectionsAndExecutionsEmpty(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "*")
	do(t, c, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/runners",
		testutil.MustJSON(t, map[string]any{"id": "r"})).Body.Close()

	connRes := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/runners/r/connections", "")
	if connRes.StatusCode != http.StatusOK {
		t.Fatalf("connections status = %d", connRes.StatusCode)
	}
	var conns struct {
		Connections []any `json:"connections"`
	}
	decode(t, connRes, &conns)
	if len(conns.Connections) != 0 {
		t.Fatalf("connections = %d, want 0", len(conns.Connections))
	}

	execRes := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/runners/r/runs", "")
	if execRes.StatusCode != http.StatusOK {
		t.Fatalf("runs status = %d", execRes.StatusCode)
	}
	var execs struct {
		Executions []any `json:"runs"`
	}
	decode(t, execRes, &execs)
	if len(execs.Executions) != 0 {
		t.Fatalf("runs = %d, want 0", len(execs.Executions))
	}
}

// The runners list pages by cursor in id order, carries each runner's live
// state, and filters by search and status.
func TestRunnersListPagesWithLiveState(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "*")
	for _, id := range []string{"r1", "r2", "r3"} {
		do(t, c, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/runners",
			testutil.MustJSON(t, map[string]any{"id": id})).Body.Close()
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	v := "1.12.0"
	h.live.put("org-1", "r2", domain.RunnerConnection{ID: "c2", RunnerID: "r2", AgentVersion: &v, ConnectedAt: now, LastHeartbeat: now})
	h.live.put("org-1", "r2", domain.RunnerConnection{ID: "c3", RunnerID: "r2", ConnectedAt: now, LastHeartbeat: now.Add(-time.Second)})

	type page struct {
		Runners []struct {
			ID                string     `json:"id"`
			ActiveConnections int        `json:"activeConnections"`
			Version           *string    `json:"version"`
			LastHeartbeat     *time.Time `json:"lastHeartbeat"`
		} `json:"runners"`
		NextCursor string `json:"nextCursor"`
		Total      *int   `json:"total"`
	}
	get := func(query string) page {
		t.Helper()
		res := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/runners?"+query, "")
		if res.StatusCode != http.StatusOK {
			t.Fatalf("%s: status = %d", query, res.StatusCode)
		}
		var p page
		decode(t, res, &p)
		return p
	}

	first := get("limit=2")
	if len(first.Runners) != 2 || first.Runners[0].ID != "r1" || first.Total == nil || *first.Total != 3 || first.NextCursor == "" {
		t.Fatalf("first page = %+v", first)
	}
	r2 := first.Runners[1]
	if r2.ActiveConnections != 2 || r2.Version == nil || *r2.Version != v || r2.LastHeartbeat == nil || !r2.LastHeartbeat.Equal(now) {
		t.Errorf("r2 live state = %+v", r2)
	}
	second := get("limit=2&after=" + first.NextCursor)
	if len(second.Runners) != 1 || second.Runners[0].ID != "r3" || second.Total != nil || second.NextCursor != "" {
		t.Fatalf("second page = %+v", second)
	}
	if p := get("q=R3"); len(p.Runners) != 1 || p.Runners[0].ID != "r3" {
		t.Errorf("q=R3 = %+v", p.Runners)
	}
	res := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/runners?after=garbage", "")
	res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Errorf("bad cursor status = %d, want 400", res.StatusCode)
	}
}

func TestRunnersList_MissingPermissionReturns403(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "tasks.read") // runners.read required
	res := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/runners", "")
	defer res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", res.StatusCode)
	}
}

func TestRunnerSubResourcesMissingRunnerReturn404(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "*")

	for _, path := range []string{
		"/api/v1/orgs/org-1/runners/missing",
		"/api/v1/orgs/org-1/runners/missing/connections",
		"/api/v1/orgs/org-1/runners/missing/runs",
		"/api/v1/orgs/org-1/runners/missing/tokens",
	} {
		res := do(t, c, http.MethodGet, h.srv.URL+path, "")
		if res.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s status = %d, want 404", path, res.StatusCode)
		}
		res.Body.Close()
	}
}

// A runner's variables reach its tasks' runs, so setting them needs
// tasks.manage.edit on the runner on top of runners.manage.edit.
func TestRunnerEnvNeedsTaskEdit(t *testing.T) {
	h := newHarness(t)
	admin := h.authedClient(t, "org-1", "*")
	res := do(t, admin, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/runners", testutil.MustJSON(t, map[string]any{"id": "r"}))
	res.Body.Close()
	env := testutil.MustJSON(t, map[string]any{"env": map[string]string{"DOMAIN": "a.example"}})

	runnerOnly := h.authedClient(t, "org-1", "runners.read", "runners.manage.edit")
	res = do(t, runnerOnly, http.MethodPatch, h.srv.URL+"/api/v1/orgs/org-1/runners/r", env)
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("env without tasks.manage.edit: status = %d, want 403", res.StatusCode)
	}
	scoped := h.authedClient(t, "org-1", "runners.read", "runners.manage.edit", "runners.[r].tasks.manage.edit")
	res = do(t, scoped, http.MethodPatch, h.srv.URL+"/api/v1/orgs/org-1/runners/r", env)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("env with a runner-scoped task grant: status = %d, want 200", res.StatusCode)
	}
	res = do(t, admin, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/runners/r", "")
	var got struct {
		Runner struct{ Env map[string]string } `json:"runner"`
	}
	decode(t, res, &got)
	if got.Runner.Env["DOMAIN"] != "a.example" {
		t.Fatalf("runner env = %v", got.Runner.Env)
	}
}
