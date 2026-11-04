package runnershandlers_test

import (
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

