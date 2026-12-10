package taskshandlers_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/testutil"

	"github.com/runwisp/station-backend/internal/domain"
)

func TestListTasksExposesNextRun(t *testing.T) {
	h := newHarness(t)
	h.seedRunner("org-1", "r")
	c := h.authedClient(t, "org-1", "*")

	createRes := do(t, c, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/tasks",
		testutil.MustJSON(t, map[string]any{"runnerIds": []string{"r"}, "name": "n", "kind": "task", "script": testScript}))
	var created struct {
		Task struct {
			Task struct{ ID string } `json:"task"`
		} `json:"task"`
	}
	decodeCreated(t, createRes, &created)
	taskID := created.Task.Task.ID

	// Seed a schedule with a known next-run so the list DTO can surface it.
	next := time.Now().Add(time.Hour).UTC().Truncate(time.Millisecond)
	repo, _, _ := h.repo.Open(context.Background(), "org-1")
	store := repo.(*fakeRepo).s
	store.mu.Lock()
	store.schedules[taskID] = map[string]domain.Schedule{
		"s1": {ID: "s1", TaskID: taskID, Cron: "*/5 * * * *", Enabled: true, NextRunAt: &next},
	}
	store.mu.Unlock()

	listRes := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/tasks", "")
	if listRes.StatusCode != http.StatusOK {
		t.Fatalf("list status = %d", listRes.StatusCode)
	}
	var listed struct {
		Tasks []struct {
			ID          string     `json:"id"`
			NextRunAt   *time.Time `json:"nextRunAt"`
			NextRunCron string     `json:"nextRunCron"`
		} `json:"tasks"`
	}
	decode(t, listRes, &listed)
	if len(listed.Tasks) != 1 {
		t.Fatalf("tasks = %+v", listed.Tasks)
	}
	if listed.Tasks[0].NextRunAt == nil || !listed.Tasks[0].NextRunAt.Equal(next) {
		t.Fatalf("nextRunAt = %v, want %v", listed.Tasks[0].NextRunAt, next)
	}
	if listed.Tasks[0].NextRunCron != "*/5 * * * *" {
		t.Fatalf("nextRunCron = %q", listed.Tasks[0].NextRunCron)
	}
}

func TestListTasksExposesLastRun(t *testing.T) {
	h := newHarness(t)
	h.seedRunner("org-1", "r")
	c := h.authedClient(t, "org-1", "*")

	createRes := do(t, c, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/tasks",
		testutil.MustJSON(t, map[string]any{"runnerIds": []string{"r"}, "name": "n", "kind": "task", "script": testScript}))
	var created struct {
		Task struct {
			Task struct{ ID string } `json:"task"`
		} `json:"task"`
	}
	decodeCreated(t, createRes, &created)
	taskID := created.Task.Task.ID

	// Seed two executions; the newer id (later ULID) is the "latest run".
	started := time.Now().Add(-2 * time.Minute).UTC().Truncate(time.Millisecond)
	finished := started.Add(4 * time.Second)
	repo, _, _ := h.repo.Open(context.Background(), "org-1")
	store := repo.(*fakeRepo).s
	store.mu.Lock()
	store.executions[taskID] = []domain.Execution{
		{ID: "01AAA", TaskID: taskID, Status: "ok"},
		{ID: "01ZZZ", TaskID: taskID, Status: "err", StartedAt: &started, FinishedAt: &finished},
	}
	store.mu.Unlock()

	listRes := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/tasks", "")
	if listRes.StatusCode != http.StatusOK {
		t.Fatalf("list status = %d", listRes.StatusCode)
	}
	var listed struct {
		Tasks []struct {
			LastRunStatus     string     `json:"lastRunStatus"`
			LastRunAt         *time.Time `json:"lastRunAt"`
			LastRunDurationMs *int64     `json:"lastRunDurationMs"`
			LastExecutionID   string     `json:"lastRunId"`
		} `json:"tasks"`
	}
	decode(t, listRes, &listed)
	if len(listed.Tasks) != 1 {
		t.Fatalf("tasks = %+v", listed.Tasks)
	}
	got := listed.Tasks[0]
	if got.LastRunStatus != "err" || got.LastExecutionID != "01ZZZ" {
		t.Fatalf("lastRun status/id = %q/%q, want err/01ZZZ", got.LastRunStatus, got.LastExecutionID)
	}
	if got.LastRunAt == nil || !got.LastRunAt.Equal(started) {
		t.Fatalf("lastRunAt = %v, want %v", got.LastRunAt, started)
	}
	if got.LastRunDurationMs == nil || *got.LastRunDurationMs != 4000 {
		t.Fatalf("lastRunDurationMs = %v, want 4000", got.LastRunDurationMs)
	}
}

// A run that never started (crashed before start, or queued) is dated by its
// creation, so the list's time matches the status beside it.
func TestListTasksDatesUnstartedRunByCreation(t *testing.T) {
	h := newHarness(t)
	h.seedRunner("org-1", "r")
	c := h.authedClient(t, "org-1", "*")

	createRes := do(t, c, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/tasks",
		testutil.MustJSON(t, map[string]any{"runnerIds": []string{"r"}, "name": "n", "kind": "task", "script": testScript}))
	var created struct {
		Task struct {
			Task struct{ ID string } `json:"task"`
		} `json:"task"`
	}
	decodeCreated(t, createRes, &created)
	taskID := created.Task.Task.ID

	at := time.Now().Add(-20 * time.Minute).UTC().Truncate(time.Millisecond)
	repo, _, _ := h.repo.Open(context.Background(), "org-1")
	store := repo.(*fakeRepo).s
	store.mu.Lock()
	store.executions[taskID] = []domain.Execution{{ID: "01ZZZ", TaskID: taskID, Status: "crashed", CreatedAt: at}}
	store.mu.Unlock()

	var listed struct {
		Tasks []struct {
			LastRunAt *time.Time `json:"lastRunAt"`
		} `json:"tasks"`
	}
	decode(t, do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/tasks", ""), &listed)
	if len(listed.Tasks) != 1 || listed.Tasks[0].LastRunAt == nil || !listed.Tasks[0].LastRunAt.Equal(at) {
		t.Fatalf("tasks = %+v, want lastRunAt %v", listed.Tasks, at)
	}
}

// The list says which tasks take parameters, and which can't run without them.
func TestListTasksFlagsParams(t *testing.T) {
	h := newHarness(t)
	h.seedRunner("org-1", "r")
	c := h.authedClient(t, "org-1", "*")
	for name, def := range map[string]map[string]any{
		"plain":    nil,
		"optional": {"p": map[string]any{"kind": "env"}},
		"needed":   {"p": map[string]any{"kind": "env", "required": true}},
	} {
		res := do(t, c, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/tasks",
			testutil.MustJSON(t, map[string]any{"runnerIds": []string{"r"}, "name": name, "kind": "task", "script": testScript, "inputDefinition": def}))
		if res.StatusCode != http.StatusCreated && res.StatusCode != http.StatusOK {
			t.Fatalf("create %s: status %d", name, res.StatusCode)
		}
		_ = res.Body.Close()
	}
	var listed struct {
		Tasks []struct {
			Name        string `json:"name"`
			HasParams   bool   `json:"hasParams"`
			NeedsParams bool   `json:"needsParams"`
		} `json:"tasks"`
	}
	decode(t, do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/tasks", ""), &listed)
	want := map[string][2]bool{"plain": {false, false}, "optional": {true, false}, "needed": {true, true}}
	if len(listed.Tasks) != len(want) {
		t.Fatalf("tasks = %+v", listed.Tasks)
	}
	for _, tk := range listed.Tasks {
		if w := want[tk.Name]; tk.HasParams != w[0] || tk.NeedsParams != w[1] {
			t.Errorf("%s: hasParams/needsParams = %v/%v, want %v/%v", tk.Name, tk.HasParams, tk.NeedsParams, w[0], w[1])
		}
	}
}

func TestNestedListsReturnFreshShape(t *testing.T) {
	h := newHarness(t)
	h.seedRunner("org-1", "r")
	c := h.authedClient(t, "org-1", "*")

	createRes := do(t, c, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/tasks",
		testutil.MustJSON(t, map[string]any{
			"runnerIds": []string{"r"},
			"name":      "n",
			"kind":      "task",
			"script":    testScript,
			"schedules": []map[string]any{{"cron": "* * * * *", "timezone": "UTC"}},
		}))
	var created struct {
		Task struct {
			Task struct{ ID string } `json:"task"`
		} `json:"task"`
	}
	decodeCreated(t, createRes, &created)
	id := created.Task.Task.ID

	// A task's schedules and triggers come with the task; an empty list is
	// [], never null.
	res := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/tasks/"+id, "")
	if res.StatusCode != http.StatusOK {
		t.Fatalf("get task status = %d", res.StatusCode)
	}
	var got struct {
		Task struct {
			Schedules []struct{ Cron string } `json:"schedules"`
			Triggers  *[]any                  `json:"triggers"`
		} `json:"task"`
	}
	decode(t, res, &got)
	if len(got.Task.Schedules) != 1 || got.Task.Schedules[0].Cron != "* * * * *" {
		t.Fatalf("schedules = %+v", got.Task.Schedules)
	}
	if got.Task.Triggers == nil || len(*got.Task.Triggers) != 0 {
		t.Fatalf("triggers = %v, want []", got.Task.Triggers)
	}
}

func TestListExecutionsByTask(t *testing.T) {
	h := newHarness(t)
	h.seedRunner("org-1", "r")
	c := h.authedClient(t, "org-1", "*")

	createRes := do(t, c, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/tasks",
		testutil.MustJSON(t, map[string]any{"runnerIds": []string{"r"}, "name": "n", "kind": "task", "script": testScript}))
	var created struct {
		Task struct {
			Task struct{ ID string } `json:"task"`
		} `json:"task"`
	}
	decodeCreated(t, createRes, &created)
	id := created.Task.Task.ID

	repo, _, _ := h.repo.Open(context.Background(), "org-1")
	store := repo.(*fakeRepo).s
	store.mu.Lock()
	store.executions[id] = []domain.Execution{
		{ID: "e2", TaskID: id, RunnerID: "r", Status: domain.ExecutionStatusOK, UpdatedAt: time.Unix(2, 0)},
		{ID: "e1", TaskID: id, RunnerID: "r", Status: domain.ExecutionStatusErr, UpdatedAt: time.Unix(1, 0)},
	}
	store.mu.Unlock()

	res := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/tasks/"+id+"/runs?limit=10", "")
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", res.StatusCode)
	}
	var body struct {
		Executions []struct {
			ID, TaskID, RunnerID, Status string
		} `json:"runs"`
	}
	decode(t, res, &body)
	if len(body.Executions) != 2 || body.Executions[0].ID != "e2" || body.Executions[0].TaskID != id {
		t.Fatalf("runs = %+v", body.Executions)
	}
}

func TestListExecutionsByTaskMissingPermissionReturns403(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "tasks.manage") // no tasks.read
	res := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/tasks/anything/runs", "")
	if res.StatusCode != http.StatusForbidden {
		t.Errorf("status = %d, want 403", res.StatusCode)
	}
	res.Body.Close()
}

// TestOrgLogStorage: an org starts on inherit, a manager can pick a mode
// (inherit resets it), a reader can't, and unknown modes are rejected.
func TestOrgLogStorage(t *testing.T) {
	h := newHarness(t)
	url := h.srv.URL + "/api/v1/orgs/org-1/settings/log-storage"
	manager := h.authedClient(t, "org-1", "org.read", "org.manage")
	reader := h.authedClient(t, "org-1", "org.read")

	get := func() (mode string) {
		res := do(t, manager, http.MethodGet, url, "")
		var body struct{ Mode string }
		decode(t, res, &body)
		return body.Mode
	}
	if got := get(); got != "inherit" {
		t.Fatalf("initial mode = %q, want inherit", got)
	}
	if res := do(t, reader, http.MethodPut, url, `{"mode":"runner"}`); res.StatusCode != http.StatusForbidden {
		t.Errorf("reader PUT = %d, want 403", res.StatusCode)
	}
	if res := do(t, manager, http.MethodPut, url, `{"mode":"bogus"}`); res.StatusCode != http.StatusUnprocessableEntity {
		t.Errorf("bogus PUT = %d, want 422", res.StatusCode)
	}
	if res := do(t, manager, http.MethodPut, url, `{"mode":"runner"}`); res.StatusCode != http.StatusOK {
		t.Fatalf("PUT = %d", res.StatusCode)
	}
	if got := get(); got != "runner" {
		t.Errorf("mode = %q, want runner", got)
	}
	do(t, manager, http.MethodPut, url, `{"mode":"inherit"}`)
	if got := get(); got != "inherit" {
		t.Errorf("mode after reset = %q, want inherit", got)
	}
}

// The task list pages by cursor: the first page carries the total, the last
// carries no cursor, and a cursor made for another sort is refused.
func TestTaskListPagesByCursor(t *testing.T) {
	h := newHarness(t)
	h.seedRunner("org-1", "r")
	c := h.authedClient(t, "org-1", "*")
	for _, name := range []string{"a", "b", "c"} {
		res := do(t, c, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/tasks",
			testutil.MustJSON(t, map[string]any{"runnerIds": []string{"r"}, "name": name, "kind": "task", "script": testScript}))
		res.Body.Close()
	}
	type page struct {
		Tasks      []struct{ Name string } `json:"tasks"`
		NextCursor string                  `json:"nextCursor"`
		Total      *int                    `json:"total"`
	}
	list := func(query string) page {
		t.Helper()
		res := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/tasks?"+query, "")
		if res.StatusCode != http.StatusOK {
			t.Fatalf("list %s status = %d", query, res.StatusCode)
		}
		var p page
		decode(t, res, &p)
		return p
	}
	first := list("sort=name&limit=2")
	if len(first.Tasks) != 2 || first.Tasks[0].Name != "a" || first.NextCursor == "" || first.Total == nil || *first.Total != 3 {
		t.Fatalf("first page = %+v", first)
	}
	last := list("sort=name&limit=2&after=" + first.NextCursor)
	if len(last.Tasks) != 1 || last.Tasks[0].Name != "c" || last.NextCursor != "" || last.Total != nil {
		t.Fatalf("last page = %+v", last)
	}
	res := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/tasks?sort=group&limit=2&after="+first.NextCursor, "")
	res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("cursor of another sort: status = %d, want 400", res.StatusCode)
	}
}

// The failing order reads every task it orders, so it takes one runner.
func TestListTasksFailingSortNeedsRunner(t *testing.T) {
	h := newHarness(t)
	h.seedRunner("org-1", "r")
	c := h.authedClient(t, "org-1", "*")
	for q, want := range map[string]int{
		"sort=failing":                     http.StatusBadRequest,
		"sort=failing&runnerId=r":          http.StatusOK,
		"sort=failing&dir=desc&runnerId=r": http.StatusOK,
	} {
		res := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/tasks?"+q, "")
		res.Body.Close()
		if res.StatusCode != want {
			t.Errorf("%s: status = %d, want %d", q, res.StatusCode, want)
		}
	}
}
