package runshandlers_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/runwisp/station-backend/internal/testutil"

	"github.com/runwisp/station-backend/internal/domain"
)

// ---------- bulk tests ----------

func decodeBulk(t *testing.T, res *http.Response) struct {
	Applied int `json:"applied"`
	Results []struct {
		ExecutionID    string `json:"runId"`
		Outcome        string `json:"outcome"`
		NewExecutionID string `json:"newRunId"`
	} `json:"results"`
} {
	t.Helper()
	var body struct {
		Applied int `json:"applied"`
		Results []struct {
			ExecutionID    string `json:"runId"`
			Outcome        string `json:"outcome"`
			NewExecutionID string `json:"newRunId"`
		} `json:"results"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatalf("decode bulk: %v", err)
	}
	return body
}

func TestBulkDeleteRestore_RoundTrips(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "*")
	h.seedRunner("org-1", "r")
	// One terminal (deletable), one running (skipped).
	h.seedExecution("org-1", domain.Execution{ID: "exe-ok", TaskID: "t", RunnerID: "r", Status: domain.ExecutionStatusOK})
	h.seedExecution("org-1", domain.Execution{ID: "exe-run", TaskID: "t", RunnerID: "r", Status: domain.ExecutionStatusRunning})

	res := do(t, c, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/runs/bulk/delete",
		testutil.MustJSON(t, map[string]any{"runIds": []string{"exe-ok", "exe-run", "exe-missing"}}), nil)
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status=%d want 200", res.StatusCode)
	}
	got := decodeBulk(t, res)
	if got.Applied != 1 {
		t.Fatalf("applied=%d want 1", got.Applied)
	}
	byID := map[string]string{}
	for _, r := range got.Results {
		byID[r.ExecutionID] = r.Outcome
	}
	// delete is a guarded UPDATE: a missing or ineligible row both report
	// "skipped" (it cannot tell them apart without an extra read).
	if byID["exe-ok"] != "ok" || byID["exe-run"] != "skipped" || byID["exe-missing"] != "skipped" {
		t.Fatalf("outcomes=%v", byID)
	}

	// The deleted row is soft-deleted (deletedAt set); the sibling is untouched.
	store, _, _ := h.repo.Open(context.Background(), "org-1")
	fr := store.(*fakeRepo)
	fr.s.mu.Lock()
	deletedAt := fr.s.executions["exe-ok"].DeletedAt
	stillLive := fr.s.executions["exe-run"].DeletedAt
	fr.s.mu.Unlock()
	if deletedAt == nil {
		t.Fatalf("exe-ok: expected deletedAt to be set")
	}
	if stillLive != nil {
		t.Fatalf("exe-run: expected deletedAt to stay unset")
	}

	// Restore returns it.
	rr := do(t, c, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/runs/bulk/restore",
		testutil.MustJSON(t, map[string]any{"runIds": []string{"exe-ok"}}), nil)
	defer rr.Body.Close()
	if got := decodeBulk(t, rr); got.Applied != 1 {
		t.Fatalf("restore applied=%d want 1", got.Applied)
	}
}

func TestBulkRerun_ReenqueuesTerminalOnly(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "*")
	h.seedRunner("org-1", "r")
	h.seedTask("org-1", "r", "t")
	h.seedExecution("org-1", domain.Execution{
		ID: "exe-ok", TaskID: "t", RunnerID: "r", Status: domain.ExecutionStatusErr,
		InputValues: map[string]string{"k": "v"}, Priority: 7,
	})
	h.seedExecution("org-1", domain.Execution{ID: "exe-run", TaskID: "t", RunnerID: "r", Status: domain.ExecutionStatusRunning})

	res := do(t, c, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/runs/bulk/rerun",
		testutil.MustJSON(t, map[string]any{"runIds": []string{"exe-ok", "exe-run"}}), nil)
	defer res.Body.Close()
	got := decodeBulk(t, res)
	if got.Applied != 1 {
		t.Fatalf("applied=%d want 1", got.Applied)
	}
	if len(h.pub.enqueues) != 1 {
		t.Fatalf("enqueues=%d want 1", len(h.pub.enqueues))
	}
	cmd := h.pub.enqueues[0]
	if cmd.TaskID != "t" || cmd.Priority != 7 || cmd.InputValues["k"] != "v" {
		t.Fatalf("reenqueued cmd=%+v", cmd)
	}
	// The new execution id is reported back for the row that reran.
	for _, r := range got.Results {
		if r.ExecutionID == "exe-ok" && r.NewExecutionID != cmd.ExecutionID {
			t.Fatalf("newExecutionId=%q want %q", r.NewExecutionID, cmd.ExecutionID)
		}
	}
}

func TestBulkCancel_StopsActiveOnly(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "*")
	h.seedRunner("org-1", "r")
	h.reg.put(domain.RunnerConnection{ID: "conn-1", RunnerID: "r"})
	h.seedExecution("org-1", domain.Execution{ID: "exe-run", TaskID: "t", RunnerID: "r", Status: domain.ExecutionStatusRunning})
	h.seedExecution("org-1", domain.Execution{ID: "exe-done", TaskID: "t", RunnerID: "r", Status: domain.ExecutionStatusOK})

	res := do(t, c, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/runs/bulk/cancel",
		testutil.MustJSON(t, map[string]any{"runIds": []string{"exe-run", "exe-done"}}), nil)
	defer res.Body.Close()
	got := decodeBulk(t, res)
	if got.Applied != 1 {
		t.Fatalf("applied=%d want 1", got.Applied)
	}
	if len(h.pub.reports) != 1 || h.pub.reports[0].ExecutionID != "exe-run" {
		t.Fatalf("reports=%+v", h.pub.reports)
	}
}
