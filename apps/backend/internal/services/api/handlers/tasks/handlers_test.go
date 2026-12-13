package taskshandlers_test

import (
	"context"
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
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/config"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/services/api/router"
	"github.com/runwisp/station-backend/internal/services/api/taskmgmt"
)

// ---------- harness ----------

type harness struct {
	srv      *httptest.Server
	sessions *testutil.Sessions
	repo     *fakeRepoFor
	pub      *recordingPublisher
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	sessions := testutil.NewSessions(nil)
	repo := newFakeRepoFor()
	pub := &recordingPublisher{}
	svc := taskmgmt.New(repo, pub, memstate.NewWakeIndex(), memstate.NewConnectionRegistry(memstate.ConnRegistryDeps{}), timex.System(), nil)

	cfg := config.APIConfig{AuditRetention: 90 * 24 * time.Hour}
	cfg.Auth = config.AuthConfig{CookieName: "runwisp_session"}
	mux, _ := router.New(router.Deps{
		Sessions: sessions,
		TaskMgmt: svc,
	}, cfg)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &harness{srv: srv, sessions: sessions, repo: repo, pub: pub}
}

func (h *harness) seedRunner(orgID, runnerID string) {
	repo, _, _ := h.repo.Open(context.Background(), orgID)
	store := repo.(*fakeRepo).s
	store.mu.Lock()
	defer store.mu.Unlock()
	store.runners[runnerID] = domain.Runner{ID: runnerID, Enabled: true}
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

// ---------- helpers ----------

func decode(t *testing.T, res *http.Response, v any) {
	t.Helper()
	defer res.Body.Close()
	if err := json.NewDecoder(res.Body).Decode(v); err != nil {
		t.Fatalf("decode: %v", err)
	}
}

// decodeCreated decodes a create response's one copy as {"task": copy}.
func decodeCreated(t *testing.T, res *http.Response, v any) {
	t.Helper()
	var out struct{ Tasks []json.RawMessage }
	decode(t, res, &out)
	if len(out.Tasks) != 1 {
		t.Fatalf("created %d copies, want 1", len(out.Tasks))
	}
	if err := json.Unmarshal([]byte(`{"task":`+string(out.Tasks[0])+`}`), v); err != nil {
		t.Fatalf("decode: %v", err)
	}
}

func do(t *testing.T, c *http.Client, method, url, body string) *http.Response {
	t.Helper()
	var req *http.Request
	var err error
	if body != "" {
		req, err = http.NewRequest(method, url, strings.NewReader(body))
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

func TestTasksUnauthenticatedReturns401(t *testing.T) {
	h := newHarness(t)
	res, err := http.Get(h.srv.URL + "/api/v1/orgs/org-1/tasks")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", res.StatusCode)
	}
}

func TestTasksMissingPermissionReturns403(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "tasks.read")
	body := testutil.MustJSON(t, map[string]any{"runnerIds": []string{"r"}, "name": "n", "kind": "task", "script": testScript})
	res := do(t, c, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/tasks", body)
	defer res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", res.StatusCode)
	}
}

func TestCreateTaskUnknownRunnerReturns404(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "*")
	res := do(t, c, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/tasks",
		testutil.MustJSON(t, map[string]any{"runnerIds": []string{"missing"}, "name": "n", "kind": "task", "script": testScript}))
	defer res.Body.Close()
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", res.StatusCode)
	}
}

// TestCreateTaskExplicitKindTask covers the "kind" enum round-trip: the default
// value "task" (KindTask) is accepted by validateService and echoed back
// unchanged, rather than being rejected or silently emptied.
func TestCreateTaskExplicitKindTask(t *testing.T) {
	h := newHarness(t)
	h.seedRunner("org-1", "runner-a")
	c := h.authedClient(t, "org-1", "*")

	res := do(t, c, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/tasks",
		testutil.MustJSON(t, map[string]any{"runnerIds": []string{"runner-a"}, "name": "n", "kind": "task", "script": testScript}))
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", res.StatusCode)
	}
	var body struct {
		Task struct {
			Task struct {
				Kind string `json:"kind"`
			} `json:"task"`
		} `json:"task"`
	}
	decodeCreated(t, res, &body)
	if body.Task.Task.Kind != "task" {
		t.Fatalf("kind = %q, want %q", body.Task.Task.Kind, "task")
	}
}

func TestCreateTaskHappyPathWithSchedule(t *testing.T) {
	h := newHarness(t)
	h.seedRunner("org-1", "runner-a")
	c := h.authedClient(t, "org-1", "*")

	body := testutil.MustJSON(t, map[string]any{
		"runnerIds": []string{"runner-a"},
		"name":      "hello",
		"kind":      "task",
		"script":    testScript,
		"schedules": []map[string]any{
			{"cron": "*/5 * * * *", "timezone": "UTC"},
		},
	})
	res := do(t, c, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/tasks", body)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", res.StatusCode)
	}
	var created struct {
		Task struct {
			Task struct {
				ID       string `json:"id"`
				Name     string `json:"name"`
				RunnerID string `json:"runnerId"`
			} `json:"task"`
			Schedules []struct {
				Cron     string `json:"cron"`
				Timezone string `json:"timezone"`
			} `json:"schedules"`
			Triggers []any `json:"triggers"`
		} `json:"task"`
	}
	decodeCreated(t, res, &created)
	if created.Task.Task.ID == "" || created.Task.Task.Name != "hello" || created.Task.Task.RunnerID != "runner-a" {
		t.Fatalf("unexpected task: %+v", created.Task.Task)
	}
	if len(created.Task.Schedules) != 1 || created.Task.Schedules[0].Cron != "*/5 * * * *" {
		t.Fatalf("schedules = %+v", created.Task.Schedules)
	}

	// Schedule upsert event was published.
	if len(h.pub.events) != 1 {
		t.Fatalf("publish events = %d, want 1", len(h.pub.events))
	}
	if h.pub.events[0].Topic != msg.TopicScheduleUpsert("org-1") {
		t.Fatalf("topic = %q", h.pub.events[0].Topic)
	}
}

func TestTaskCRUDLifecycle(t *testing.T) {
	h := newHarness(t)
	h.seedRunner("org-1", "r")
	c := h.authedClient(t, "org-1", "*")

	// Create
	createRes := do(t, c, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/tasks",
		testutil.MustJSON(t, map[string]any{"runnerIds": []string{"r"}, "name": "n", "kind": "task", "script": testScript}))
	if createRes.StatusCode != http.StatusOK {
		t.Fatalf("create status = %d", createRes.StatusCode)
	}
	var created struct {
		Task struct {
			Task struct{ ID string } `json:"task"`
		} `json:"task"`
	}
	decodeCreated(t, createRes, &created)
	taskID := created.Task.Task.ID

	// List
	listRes := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/tasks", "")
	if listRes.StatusCode != http.StatusOK {
		t.Fatalf("list status = %d", listRes.StatusCode)
	}
	var listed struct {
		Tasks []struct{ ID string } `json:"tasks"`
	}
	decode(t, listRes, &listed)
	if len(listed.Tasks) != 1 || listed.Tasks[0].ID != taskID {
		t.Fatalf("listed = %+v", listed.Tasks)
	}

	// Get
	getRes := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/tasks/"+taskID, "")
	if getRes.StatusCode != http.StatusOK {
		t.Fatalf("get status = %d", getRes.StatusCode)
	}
	getRes.Body.Close()

	// Patch: change name (mutable). Must not change runnerId.
	patchRes := do(t, c, http.MethodPatch, h.srv.URL+"/api/v1/orgs/org-1/tasks/"+taskID,
		testutil.MustJSON(t, map[string]any{"name": "renamed"}))
	if patchRes.StatusCode != http.StatusOK {
		t.Fatalf("patch status = %d", patchRes.StatusCode)
	}
	patchRes.Body.Close()

	// Delete
	delRes := do(t, c, http.MethodDelete, h.srv.URL+"/api/v1/orgs/org-1/tasks/"+taskID, "")
	if delRes.StatusCode != http.StatusNoContent {
		t.Fatalf("delete status = %d", delRes.StatusCode)
	}
	delRes.Body.Close()

	// Get after delete → 404
	gone := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/tasks/"+taskID, "")
	if gone.StatusCode != http.StatusNotFound {
		t.Fatalf("post-delete status = %d, want 404", gone.StatusCode)
	}
	gone.Body.Close()
}

func TestUpdateTaskRunnerIDImmutableReturns400(t *testing.T) {
	h := newHarness(t)
	h.seedRunner("org-1", "r")
	h.seedRunner("org-1", "r2")
	c := h.authedClient(t, "org-1", "*")

	createRes := do(t, c, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/tasks",
		testutil.MustJSON(t, map[string]any{"runnerIds": []string{"r"}, "name": "n", "kind": "task", "script": testScript}))
	var created struct {
		Task struct {
			Task struct{ ID string } `json:"task"`
		} `json:"task"`
	}
	decodeCreated(t, createRes, &created)

	patchRes := do(t, c, http.MethodPatch, h.srv.URL+"/api/v1/orgs/org-1/tasks/"+created.Task.Task.ID,
		testutil.MustJSON(t, map[string]any{"runnerId": "r2"}))
	defer patchRes.Body.Close()
	if patchRes.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", patchRes.StatusCode)
	}
}

func TestTaskNotFoundEndpointsReturn404(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "*")

	for _, path := range []string{
		"/api/v1/orgs/org-1/tasks/missing",
		"/api/v1/orgs/org-1/tasks/missing/schedules",
		"/api/v1/orgs/org-1/tasks/missing/triggers",
		"/api/v1/orgs/org-1/tasks/missing/runs",
	} {
		res := do(t, c, http.MethodGet, h.srv.URL+path, "")
		if res.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s status = %d, want 404", path, res.StatusCode)
		}
		res.Body.Close()
	}
}

// A trigger starts its target's runs, so adding one needs tasks.run on the
// target: a grant scoped to one task can't chain another.
func TestTriggerTargetNeedsRunPermission(t *testing.T) {
	h := newHarness(t)
	h.seedRunner("org-1", "r")
	admin := h.authedClient(t, "org-1", "*")
	create := func(c *http.Client, body map[string]any) (*http.Response, string) {
		res := do(t, c, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/tasks", testutil.MustJSON(t, body))
		var out struct {
			Task struct {
				Task struct{ ID string } `json:"task"`
			} `json:"task"`
		}
		if res.StatusCode == http.StatusOK {
			decodeCreated(t, res, &out)
		}
		return res, out.Task.Task.ID
	}
	_, src := create(admin, map[string]any{"runnerIds": []string{"r"}, "name": "src", "kind": "task", "script": testScript})
	_, other := create(admin, map[string]any{"runnerIds": []string{"r"}, "name": "other", "kind": "task", "script": testScript})

	scoped := h.authedClient(t, "org-1", "tasks.["+src+"].manage", "tasks.["+src+"].run")
	res := do(t, scoped, http.MethodPatch, h.srv.URL+"/api/v1/orgs/org-1/tasks/"+src,
		testutil.MustJSON(t, map[string]any{"triggers": []map[string]any{{"targetTaskId": other}}}))
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("scoped chain to another task: status = %d, want 403", res.StatusCode)
	}

	res = do(t, admin, http.MethodPatch, h.srv.URL+"/api/v1/orgs/org-1/tasks/"+src,
		testutil.MustJSON(t, map[string]any{"triggers": []map[string]any{{"targetTaskId": other}}}))
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("admin chain: status = %d, want 200", res.StatusCode)
	}
	// The scoped user may still edit the chain an admin set up.
	res = do(t, scoped, http.MethodPatch, h.srv.URL+"/api/v1/orgs/org-1/tasks/"+src,
		testutil.MustJSON(t, map[string]any{"triggers": []map[string]any{{"targetTaskId": other, "condition": "always"}}}))
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("scoped edit of existing chain: status = %d, want 200", res.StatusCode)
	}
}

func TestCreateTaskOnSeveralRunnersNamesTheOneThatRefuses(t *testing.T) {
	h := newHarness(t)
	h.seedRunner("org-1", "r")
	c := h.authedClient(t, "org-1", "*")
	res := do(t, c, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/tasks",
		testutil.MustJSON(t, map[string]any{"runnerIds": []string{"r", "missing"}, "name": "n", "kind": "task", "script": testScript}))
	var body struct{ Detail string }
	decode(t, res, &body)
	if res.StatusCode != http.StatusNotFound || body.Detail != "On runner missing: runner not found." {
		t.Fatalf("status = %d, detail = %q", res.StatusCode, body.Detail)
	}
}

// A script the daemon would refuse is a 400 naming the field; one the runner
// said it can't run is a 409 naming the runner, once, however many runners
// the create spans.
func TestCreateTaskRefusesAScriptItCantRun(t *testing.T) {
	h := newHarness(t)
	h.seedRunner("org-1", "docker-box")
	repo, _, _ := h.repo.Open(context.Background(), "org-1")
	reason := "docker backend unavailable"
	repo.(*fakeRepo).s.runners["bare-metal"] = domain.Runner{ID: "bare-metal", Enabled: true, Capabilities: &domain.RunnerCapabilities{
		Container: domain.BackendCapability{Reason: &reason},
	}}
	c := h.authedClient(t, "org-1", "*")
	create := func(runners []string, script any) (int, string) {
		res := do(t, c, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/tasks",
			testutil.MustJSON(t, map[string]any{"runnerIds": runners, "name": "n", "kind": "task", "script": script}))
		var body struct{ Detail string }
		decode(t, res, &body)
		return res.StatusCode, body.Detail
	}
	bad := map[string]any{"type": "container", "script": "echo hi", "baseImage": "alpine", "ports": []map[string]any{{"host": 80, "container": 80, "protocol": "sctpx"}}}
	if status, detail := create([]string{"docker-box"}, bad); status != http.StatusBadRequest ||
		detail != `Invalid script: ports[0].protocol must be one of tcp, udp, sctp, not "sctpx".` {
		t.Fatalf("bad script: %d %q", status, detail)
	}
	container := map[string]any{"type": "container", "script": "echo hi", "baseImage": "alpine"}
	for _, runners := range [][]string{{"bare-metal"}, {"docker-box", "bare-metal"}} {
		if status, detail := create(runners, container); status != http.StatusConflict ||
			detail != "Runner bare-metal can't run container scripts: docker backend unavailable." {
			t.Fatalf("%v: %d %q", runners, status, detail)
		}
	}
}
