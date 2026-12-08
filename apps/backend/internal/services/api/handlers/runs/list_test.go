package runshandlers_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
)

// ---------- events (timeline) tests ----------

func TestExecutionEvents_ReturnsTimeline(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "*")
	h.seedRunner("org-1", "r")
	h.seedExecution("org-1", domain.Execution{ID: "exe-1", RunnerID: "r", Status: domain.ExecutionStatusRunning})
	ts := time.Now().UTC().Truncate(time.Millisecond)
	// enqueued is synthesized from the row; dispatched is stored.
	h.seedEvents("org-1", "exe-1",
		domain.ExecutionEvent{ID: "ev2", ExecutionID: "exe-1", TS: ts.Add(time.Second), Kind: domain.ExecutionEventDispatched, Detail: "attempt 1"},
	)

	res := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/runners/r/runs/exe-1/events", "", nil)
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", res.StatusCode)
	}
	var out struct {
		Events []struct {
			ID     string `json:"id"`
			Kind   string `json:"kind"`
			Detail string `json:"detail"`
		} `json:"events"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out.Events) != 2 {
		t.Fatalf("events=%d, want 2", len(out.Events))
	}
	if out.Events[0].Kind != "enqueued" || out.Events[1].Kind != "dispatched" || out.Events[1].Detail != "attempt 1" {
		t.Errorf("timeline = %+v", out.Events)
	}
}

func TestExecutionEvents_MissingExecutionReturns404(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "*")
	h.seedRunner("org-1", "r")
	res := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/runners/r/runs/missing/events", "", nil)
	defer res.Body.Close()
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", res.StatusCode)
	}
}

func TestExecutionEvents_RunnerMismatchReturns404(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "*")
	h.seedRunner("org-1", "r1")
	h.seedRunner("org-1", "r2")
	h.seedExecution("org-1", domain.Execution{ID: "exe-1", RunnerID: "r2"})
	res := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/runners/r1/runs/exe-1/events", "", nil)
	defer res.Body.Close()
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", res.StatusCode)
	}
}

// ---------- org-wide recent-executions tests ----------

func TestListRecentExecutions_OrgWideNewestFirst(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "*")
	// Two runners; the org-wide list spans both, no runner scope in the path.
	h.seedExecution("org-1", domain.Execution{ID: "01A", RunnerID: "r1", Status: domain.ExecutionStatusOK})
	h.seedExecution("org-1", domain.Execution{ID: "01C", RunnerID: "r2", Status: domain.ExecutionStatusRunning})
	h.seedExecution("org-1", domain.Execution{ID: "01B", RunnerID: "r1", Status: domain.ExecutionStatusErr})

	res := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/runs?limit=2", "", nil)
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", res.StatusCode)
	}
	var out struct {
		Executions []struct {
			ID       string `json:"id"`
			RunnerID string `json:"runnerId"`
		} `json:"runs"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	// limit=2 keeps the two newest (id DESC): 01C then 01B.
	if len(out.Executions) != 2 {
		t.Fatalf("runs=%d, want 2 (limit honored)", len(out.Executions))
	}
	if out.Executions[0].ID != "01C" || out.Executions[1].ID != "01B" {
		t.Errorf("order = %s,%s, want 01C,01B (newest first)", out.Executions[0].ID, out.Executions[1].ID)
	}
}

func TestListExecutions_FiltersAndTotal(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "*")
	h.seedExecution("org-1", domain.Execution{ID: "01A", RunnerID: "r1", TaskID: "t1", Status: domain.ExecutionStatusOK})
	h.seedExecution("org-1", domain.Execution{ID: "01B", RunnerID: "r1", TaskID: "t2", Status: domain.ExecutionStatusErr})
	h.seedExecution("org-1", domain.Execution{ID: "01C", RunnerID: "r2", TaskID: "t1", Status: domain.ExecutionStatusOK})

	type page struct {
		Executions []struct {
			ID string `json:"id"`
		} `json:"runs"`
		Total      *int   `json:"total"`
		NextCursor string `json:"nextCursor"`
	}
	get := func(query string) (ids []string, p page) {
		t.Helper()
		res := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/runs"+query, "", nil)
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("%s: status = %d, want 200", query, res.StatusCode)
		}
		if err := json.NewDecoder(res.Body).Decode(&p); err != nil {
			t.Fatalf("decode: %v", err)
		}
		for _, e := range p.Executions {
			ids = append(ids, e.ID)
		}
		return ids, p
	}
	list := func(query string) ([]string, int) {
		t.Helper()
		ids, p := get(query)
		if p.Total == nil {
			t.Fatalf("%s: first page without a total", query)
		}
		return ids, *p.Total
	}

	if ids, total := list(""); len(ids) != 3 || total != 3 {
		t.Errorf("no filters: ids=%v total=%d, want all 3", ids, total)
	}
	if ids, total := list("?runnerId=r1"); len(ids) != 2 || total != 2 {
		t.Errorf("runnerId=r1: ids=%v total=%d, want 2", ids, total)
	}
	if ids, total := list("?taskId=t1&status=ok"); len(ids) != 2 || total != 2 {
		t.Errorf("taskId=t1&status=ok: ids=%v total=%d, want 2", ids, total)
	}
	// total is the filtered count even when the page is smaller; the next
	// page follows the cursor and carries no total.
	ids, first := get("?limit=1")
	if len(ids) != 1 || ids[0] != "01C" || first.Total == nil || *first.Total != 3 || first.NextCursor == "" {
		t.Fatalf("limit=1: ids=%v page=%+v, want [01C] of 3 with a cursor", ids, first)
	}
	ids, second := get("?limit=1&after=" + first.NextCursor)
	if len(ids) != 1 || ids[0] != "01B" || second.Total != nil || second.NextCursor == "" {
		t.Fatalf("after: ids=%v page=%+v, want [01B], no total", ids, second)
	}
	res := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/runs?sort=duration&after="+first.NextCursor, "", nil)
	res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("cursor of another sort: status = %d, want 400", res.StatusCode)
	}
}

func TestListRecentExecutions_MissingPermissionReturns403(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "runners.read") // tasks.read required
	res := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/runs", "", nil)
	defer res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", res.StatusCode)
	}
}

func TestSummary_BucketsAndSuccessRate(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "*")
	started := time.UnixMilli(1_000)
	finished := time.UnixMilli(3_000) // 2000ms successful run
	laterFail := time.UnixMilli(9_000)
	h.seedExecution("org-1", domain.Execution{ID: "01A", RunnerID: "r1", Status: domain.ExecutionStatusOK, StartedAt: &started, FinishedAt: &finished})
	h.seedExecution("org-1", domain.Execution{ID: "01B", RunnerID: "r1", Status: domain.ExecutionStatusErr, FinishedAt: &finished})
	h.seedExecution("org-1", domain.Execution{ID: "01C", RunnerID: "r1", Status: domain.ExecutionStatusTimeout, FinishedAt: &laterFail})
	h.seedExecution("org-1", domain.Execution{ID: "01D", RunnerID: "r1", Status: domain.ExecutionStatusRunning})
	h.seedExecution("org-1", domain.Execution{ID: "01E", RunnerID: "r1", Status: domain.ExecutionStatusPending})
	// Soft-deleted rows must not count toward any bucket.
	deleted := time.UnixMilli(5_000)
	h.seedExecution("org-1", domain.Execution{ID: "01F", RunnerID: "r1", Status: domain.ExecutionStatusOK, DeletedAt: &deleted})

	res := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/runs/summary", "", nil)
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", res.StatusCode)
	}
	var out struct {
		Summary struct {
			Total                int64    `json:"total"`
			Succeeded            int64    `json:"succeeded"`
			Failed               int64    `json:"failed"`
			Active               int64    `json:"active"`
			Pending              int64    `json:"pending"`
			SuccessRate          *float64 `json:"successRate"`
			LastFailureAt        *string  `json:"lastFailureAt"`
			AvgSuccessDurationMs *int64   `json:"avgSuccessDurationMs"`
			WindowHours          int      `json:"windowHours"`
		} `json:"summary"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	s := out.Summary
	if s.WindowHours != 24 {
		t.Errorf("windowHours = %d, want 24", s.WindowHours)
	}
	if s.Total != 5 || s.Succeeded != 1 || s.Failed != 2 || s.Active != 1 || s.Pending != 1 {
		t.Fatalf("buckets = total %d succ %d fail %d active %d pending %d; want 5/1/2/1/1 (deleted excluded)",
			s.Total, s.Succeeded, s.Failed, s.Active, s.Pending)
	}
	if s.SuccessRate == nil || *s.SuccessRate < 0.33 || *s.SuccessRate > 0.34 {
		t.Errorf("successRate = %v, want ~0.333 (1/(1+2))", s.SuccessRate)
	}
	if s.AvgSuccessDurationMs == nil || *s.AvgSuccessDurationMs != 2000 {
		t.Errorf("avgSuccessDurationMs = %v, want 2000", s.AvgSuccessDurationMs)
	}
	if s.LastFailureAt == nil {
		t.Errorf("lastFailureAt = nil, want the most recent failure time")
	}
}

// A task's rollup counts its runs only, over the asked window, and a caller
// holding tasks.read for that one task may read it.
func TestSummary_OneTaskForAScopedCaller(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "tasks.[t1].read")
	h.seedExecution("org-1", domain.Execution{ID: "01A", RunnerID: "r1", TaskID: "t1", Status: domain.ExecutionStatusOK})
	h.seedExecution("org-1", domain.Execution{ID: "01B", RunnerID: "r1", TaskID: "t2", Status: domain.ExecutionStatusErr})
	for _, q := range []string{"?taskId=t1&windowHours=168", "?windowHours=168", "?taskId=t2&windowHours=168"} {
		res := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/runs/summary"+q, "", nil)
		var out struct {
			Summary struct {
				Total       int64 `json:"total"`
				WindowHours int   `json:"windowHours"`
			} `json:"summary"`
		}
		err := json.NewDecoder(res.Body).Decode(&out)
		res.Body.Close()
		if err != nil || res.StatusCode != http.StatusOK {
			t.Fatalf("%s: status = %d (%v), want 200", q, res.StatusCode, err)
		}
		want := int64(1)
		if q == "?taskId=t2&windowHours=168" {
			want = 0 // outside the caller's scope
		}
		if out.Summary.Total != want || out.Summary.WindowHours != 168 {
			t.Errorf("%s: summary = %+v, want total %d over 168h", q, out.Summary, want)
		}
	}
}

func TestSummary_EmptyOrgNullsRateAndDuration(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "*")
	res := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/runs/summary", "", nil)
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", res.StatusCode)
	}
	var out struct {
		Summary struct {
			Total                int64    `json:"total"`
			SuccessRate          *float64 `json:"successRate"`
			AvgSuccessDurationMs *int64   `json:"avgSuccessDurationMs"`
			LastFailureAt        *string  `json:"lastFailureAt"`
			Hours                []struct {
				Start time.Time `json:"start"`
			} `json:"hours"`
		} `json:"summary"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	// The chart always gets 24 hourly bars, gaps included, ending this hour.
	if hs := out.Summary.Hours; len(hs) != 24 || time.Since(hs[23].Start) > time.Hour || hs[23].Start.Sub(hs[0].Start) != 23*time.Hour {
		t.Errorf("hours = %+v, want 24 consecutive hours ending now", hs)
	}
	// No finished runs: rate/duration/last-failure must be null, not a misleading 0.
	if out.Summary.Total != 0 || out.Summary.SuccessRate != nil || out.Summary.AvgSuccessDurationMs != nil || out.Summary.LastFailureAt != nil {
		t.Errorf("empty org summary = %+v, want all-zero/null", out.Summary)
	}
}
