package taskshandlers_test

import (
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/runwisp/station-backend/internal/testutil"
)

// A task on three runners lists the copies the caller may read: a grant on
// runners r1 and r3 leaves r2's copy out, and the differs are worked out over
// the listed copies only.
func TestGetTaskRunnersLeavesOutUnreadableCopies(t *testing.T) {
	h := newHarness(t)
	for _, r := range []string{"r1", "r2", "r3"} {
		h.seedRunner("org-1", r)
	}
	admin := h.authedClient(t, "org-1", "*")
	res := do(t, admin, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/tasks",
		testutil.MustJSON(t, map[string]any{"runnerIds": []string{"r1", "r2", "r3"}, "name": "backup", "kind": "task", "script": testScript}))
	var created struct {
		Tasks []struct {
			Task struct{ ID, RunnerID string } `json:"task"`
		} `json:"tasks"`
	}
	decode(t, res, &created)
	if len(created.Tasks) != 3 {
		t.Fatalf("created %d copies", len(created.Tasks))
	}
	r2 := created.Tasks[1].Task.ID
	res = do(t, admin, http.MethodPatch, h.srv.URL+"/api/v1/orgs/org-1/tasks/"+r2,
		testutil.MustJSON(t, map[string]any{"description": "only here"}))
	res.Body.Close()

	get := func(c *http.Client, id string) (runners, differs []string) {
		t.Helper()
		res := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/tasks/"+id+"/runners", "")
		if res.StatusCode != http.StatusOK {
			t.Fatalf("status = %d", res.StatusCode)
		}
		var out struct {
			Tasks []struct {
				Task struct{ RunnerID string } `json:"task"`
			} `json:"tasks"`
			Differs []string `json:"differs"`
		}
		decode(t, res, &out)
		for _, c := range out.Tasks {
			runners = append(runners, c.Task.RunnerID)
		}
		return runners, out.Differs
	}
	if runners, differs := get(admin, created.Tasks[2].Task.ID); !slices.Equal(runners, []string{"r3", "r1", "r2"}) || !slices.Equal(differs, []string{"description"}) {
		t.Fatalf("admin: runners %v differs %v", runners, differs)
	}
	scoped := h.authedClient(t, "org-1", "runners.[r1].tasks.read", "runners.[r3].tasks.read")
	if runners, differs := get(scoped, created.Tasks[0].Task.ID); !slices.Equal(runners, []string{"r1", "r3"}) || len(differs) != 0 {
		t.Fatalf("scoped: runners %v differs %v, want r1, r3 and no differs", runners, differs)
	}
	res = do(t, scoped, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/tasks/"+r2+"/runners", "")
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("anchor on r2: status = %d, want 403", res.StatusCode)
	}
}

// One edit reaches every listed copy; a grant missing on one runner refuses
// the whole request and names that runner.
func TestUpdateTaskRunnersNeedsEditOnEveryCopy(t *testing.T) {
	h := newHarness(t)
	for _, r := range []string{"r1", "r2"} {
		h.seedRunner("org-1", r)
	}
	admin := h.authedClient(t, "org-1", "*")
	res := do(t, admin, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/tasks",
		testutil.MustJSON(t, map[string]any{"runnerIds": []string{"r1", "r2"}, "name": "backup", "kind": "task", "script": testScript}))
	var created struct {
		Tasks []struct {
			Task struct{ ID string } `json:"task"`
		} `json:"tasks"`
	}
	decode(t, res, &created)
	url := h.srv.URL + "/api/v1/orgs/org-1/tasks/" + created.Tasks[0].Task.ID + "/runners"
	body := testutil.MustJSON(t, map[string]any{"runnerIds": []string{"r1", "r2"}, "description": "both"})

	scoped := h.authedClient(t, "org-1", "runners.[r1].tasks.manage.edit", "runners.[r1].tasks.read")
	res = do(t, scoped, http.MethodPatch, url, body)
	msg, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden || !strings.Contains(string(msg), "runner r2") {
		t.Fatalf("scoped: status = %d %s, want 403 naming r2", res.StatusCode, msg)
	}

	res = do(t, admin, http.MethodPatch, url, body)
	var out struct {
		Tasks []struct {
			Task struct{ Description string } `json:"task"`
		} `json:"tasks"`
	}
	decode(t, res, &out)
	if len(out.Tasks) != 2 || out.Tasks[0].Task.Description != "both" || out.Tasks[1].Task.Description != "both" {
		t.Fatalf("out = %+v", out)
	}
}
