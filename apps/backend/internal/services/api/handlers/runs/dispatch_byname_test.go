package runshandlers_test

import (
	"context"
	"net/http"
	"testing"
)

// The dispatch route takes the task's name on the runner as well as its id,
// and a grant scoped to the task covers both.
func TestDispatchByTaskName(t *testing.T) {
	h := newHarness(t)
	h.seedRunner("org-1", "r")
	h.seedTask("org-1", "r", "t")
	store, _, _ := h.repo.Open(context.Background(), "org-1")
	r := store.(*fakeRepo)
	r.s.mu.Lock()
	task := r.s.tasks["t"]
	task.Name = "backup"
	r.s.tasks["t"] = task
	r.s.mu.Unlock()

	for _, tc := range []struct {
		name  string
		perms []string
		want  int
	}{
		{"global grant", []string{"tasks.run"}, http.StatusAccepted},
		{"grant scoped to the task", []string{"tasks.[t].run"}, http.StatusAccepted},
		{"grant scoped to another task", []string{"tasks.[other].run"}, http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := len(h.pub.enqueues)
			c := h.authedClient(t, "org-1", tc.perms...)
			res := do(t, c, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/runners/r/tasks/backup/dispatch", "{}", nil)
			defer res.Body.Close()
			if res.StatusCode != tc.want {
				t.Fatalf("status = %d, want %d", res.StatusCode, tc.want)
			}
			if tc.want != http.StatusAccepted {
				return
			}
			if len(h.pub.enqueues) != before+1 || h.pub.enqueues[before].TaskID != "t" {
				t.Fatalf("enqueues = %+v, want one for task t", h.pub.enqueues[before:])
			}
		})
	}
}
