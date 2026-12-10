package taskshandlers_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/runwisp/station-backend/internal/testutil"
)

// createService creates a kind=service task over the API and returns its ID.
func (h *harness) createService(t *testing.T, c *http.Client, name string) string {
	t.Helper()
	res := do(t, c, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/tasks",
		testutil.MustJSON(t, map[string]any{
			"runnerIds": []string{"r"},
			"name":      name,
			"kind":      "service",
			"instances": 2,
			"script":    json.RawMessage(`{"type":"shell","script":"sleep 1"}`),
		}))
	if res.StatusCode != http.StatusOK {
		t.Fatalf("create service status = %d", res.StatusCode)
	}
	var created struct {
		Task struct {
			Task struct{ ID string } `json:"task"`
		} `json:"task"`
	}
	decodeCreated(t, res, &created)
	return created.Task.Task.ID
}

func TestGetServiceStatusNoSnapshotReturnsAvailableFalse(t *testing.T) {
	h := newHarness(t)
	h.seedRunner("org-1", "r")
	c := h.authedClient(t, "org-1", "*")
	id := h.createService(t, c, "svc")

	// No status reader wired in the harness → no snapshot on hand.
	res := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/tasks/"+id+"/service/status", "")
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", res.StatusCode)
	}
	var body struct {
		Available bool `json:"available"`
		Status    *struct {
			State string `json:"state"`
		} `json:"status"`
	}
	decode(t, res, &body)
	if body.Available || body.Status != nil {
		t.Fatalf("expected available=false with nil status, got %+v", body)
	}
}

func TestGetServiceStatusOnNonServiceReturns400(t *testing.T) {
	h := newHarness(t)
	h.seedRunner("org-1", "r")
	c := h.authedClient(t, "org-1", "*")

	createRes := do(t, c, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/tasks",
		testutil.MustJSON(t, map[string]any{"runnerIds": []string{"r"}, "name": "plain", "kind": "task", "script": testScript}))
	var created struct {
		Task struct {
			Task struct{ ID string } `json:"task"`
		} `json:"task"`
	}
	decodeCreated(t, createRes, &created)

	res := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/tasks/"+created.Task.Task.ID+"/service/status", "")
	defer res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 for non-service", res.StatusCode)
	}
}

func TestControlServiceDeliveredFalseWithoutDaemons(t *testing.T) {
	h := newHarness(t)
	h.seedRunner("org-1", "r")
	c := h.authedClient(t, "org-1", "*")
	id := h.createService(t, c, "svc")

	res := do(t, c, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/tasks/"+id+"/service/control",
		testutil.MustJSON(t, map[string]any{"action": "restart"}))
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", res.StatusCode)
	}
	var body struct {
		Delivered bool              `json:"delivered"`
		Results   []json.RawMessage `json:"results"`
	}
	decode(t, res, &body)
	// No hub wired in the harness → nothing reached a daemon.
	if body.Delivered || body.Results == nil || len(body.Results) != 0 {
		t.Fatalf("got %+v, want delivered=false and no results", body)
	}
}

func TestControlServiceInvalidActionReturns422(t *testing.T) {
	h := newHarness(t)
	h.seedRunner("org-1", "r")
	c := h.authedClient(t, "org-1", "*")
	id := h.createService(t, c, "svc")

	// "pause" is not in the action enum → huma rejects at validation (422).
	res := do(t, c, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/tasks/"+id+"/service/control",
		testutil.MustJSON(t, map[string]any{"action": "pause"}))
	defer res.Body.Close()
	if res.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 for invalid action", res.StatusCode)
	}
}

func TestControlServiceMissingPermissionReturns403(t *testing.T) {
	h := newHarness(t)
	h.seedRunner("org-1", "r")
	id := h.createService(t, h.authedClient(t, "org-1", "*"), "svc")
	// Each action needs its own permission: holding stop allows only stop.
	c := h.authedClient(t, "org-1", "tasks.read", "tasks.run.stop")
	for action, want := range map[string]int{"stop": http.StatusOK, "start": http.StatusForbidden, "restart": http.StatusForbidden} {
		res := do(t, c, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/tasks/"+id+"/service/control",
			testutil.MustJSON(t, map[string]any{"action": action}))
		res.Body.Close()
		if res.StatusCode != want {
			t.Errorf("%s: status = %d, want %d", action, res.StatusCode, want)
		}
	}
	// A grant scoped to the service covers it too.
	c = h.authedClient(t, "org-1", "tasks.["+id+"].run")
	res := do(t, c, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/tasks/"+id+"/service/control",
		testutil.MustJSON(t, map[string]any{"action": "restart"}))
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Errorf("scoped restart: status = %d, want 200", res.StatusCode)
	}
}
