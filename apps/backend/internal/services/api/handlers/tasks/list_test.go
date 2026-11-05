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
		testutil.MustJSON(t, map[string]any{"runnerId": "r", "name": "n", "kind": "task"}))
	var created struct {
		Task struct {
			Task struct{ ID string } `json:"task"`
		} `json:"task"`
	}
	decode(t, createRes, &created)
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
		testutil.MustJSON(t, map[string]any{"runnerId": "r", "name": "n", "kind": "task"}))
	var created struct {
		Task struct {
			Task struct{ ID string } `json:"task"`
		} `json:"task"`
	}
	decode(t, createRes, &created)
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

func TestNestedListsReturnFreshShape(t *testing.T) {
	h := newHarness(t)
	h.seedRunner("org-1", "r")
	c := h.authedClient(t, "org-1", "*")

	createRes := do(t, c, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/tasks",
		testutil.MustJSON(t, map[string]any{
			"runnerId":  "r",
			"name":      "n",
			"kind":      "task",
			"schedules": []map[string]any{{"cron": "* * * * *", "timezone": "UTC"}},
		}))
	var created struct {
		Task struct {
			Task struct{ ID string } `json:"task"`
		} `json:"task"`
	}
	decode(t, createRes, &created)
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
		testutil.MustJSON(t, map[string]any{"runnerId": "r", "name": "n", "kind": "task"}))
	var created struct {
		Task struct {
			Task struct{ ID string } `json:"task"`
		} `json:"task"`
	}
	decode(t, createRes, &created)
	id := created.Task.Task.ID

	repo, _, _ := h.repo.Open(context.Background(), "org-1")
	store := repo.(*fakeRepo).s
	store.mu.Lock()
	store.executions[id] = []domain.Execution{
		{ID: "e2", TaskID: id, RunnerID: "r", Status: domain.ExecutionStatusOK, UpdatedAt: time.Unix(2, 0)},
		{ID: "e1", TaskID: id, RunnerID: "r", Status: domain.ExecutionStatusErr, UpdatedAt: time.Unix(1, 0)},
	}
	store.mu.Unlock()

