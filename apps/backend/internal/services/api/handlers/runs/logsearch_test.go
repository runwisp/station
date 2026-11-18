package runshandlers_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/services/api/logsearch"
)

// getJSON issues an authed GET and decodes the JSON body into out.
func getJSON(t *testing.T, c *http.Client, url string, out any) int {
	t.Helper()
	resp, err := c.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	if out != nil && resp.StatusCode == http.StatusOK {
		if derr := json.NewDecoder(resp.Body).Decode(out); derr != nil {
			t.Fatalf("decode %s: %v", url, derr)
		}
	}
	return resp.StatusCode
}

func TestLogSearch_PerExecution(t *testing.T) {
	h := newHarness(t)
	const org, runner, exec = "org-1", "runner-1", "exec-1"
	h.seedRunner(org, runner)
	h.seedExecution(org, domain.Execution{ID: exec, TaskID: "task-1", RunnerID: runner, Status: domain.ExecutionStatusOK})
	h.search.result = logsearch.Result{
		Hits:      []msg.LogLine{{N: 3, Stream: "stdout", Text: "boom"}, {N: 7, Stream: "stderr", Text: "boom again"}},
		NextLine:  7,
		Exhausted: false,
	}

	c := h.authedClient(t, org, "logs.read")
	var body struct {
		Hits []struct {
			N      int64  `json:"n"`
			Stream string `json:"stream"`
			Text   string `json:"text"`
		} `json:"hits"`
		NextLine  int64 `json:"nextLine"`
		Exhausted bool  `json:"exhausted"`
	}
	url := h.srv.URL + "/api/v1/orgs/" + org + "/runners/" + runner + "/runs/" + exec + "/logs/search?q=boom"
	if code := getJSON(t, c, url, &body); code != http.StatusOK {
		t.Fatalf("status = %d, want 200", code)
	}
	if len(body.Hits) != 2 || body.Hits[0].Text != "boom" || body.Hits[1].N != 7 {
		t.Fatalf("hits = %+v", body.Hits)
	}
	if body.NextLine != 7 || body.Exhausted {
		t.Fatalf("nextLine=%d exhausted=%v", body.NextLine, body.Exhausted)
	}
	// The query string must reach the searcher verbatim.
	if got := h.search.inputs[0]; got.Query != "boom" || got.ExecutionID != exec {
		t.Fatalf("search input = %+v", got)
	}
}

// TestTaskLogSearch_AggregatesOnlineRunners walks two executions of a task,
// greps only the one on an online runner, and aggregates its hits.
func TestTaskLogSearch_AggregatesOnlineRunners(t *testing.T) {
	h := newHarness(t)
	const org, runnerOn, runnerOff, task = "org-1", "runner-on", "runner-off", "task-1"
	h.seedRunner(org, runnerOn)
	h.seedRunner(org, runnerOff)
	// Newest-first by ID (desc): exec-b (online) then exec-a (offline).
	h.seedExecution(org, domain.Execution{ID: "exec-b", TaskID: task, RunnerID: runnerOn, Status: domain.ExecutionStatusOK})
	h.seedExecution(org, domain.Execution{ID: "exec-a", TaskID: task, RunnerID: runnerOff, Status: domain.ExecutionStatusOK})
	h.reg.put(domain.RunnerConnection{RunnerID: runnerOn, ID: "c1"})

	h.search.result = logsearch.Result{
		Hits:      []msg.LogLine{{N: 1, Stream: "stdout", Text: "match"}},
		Exhausted: true,
	}

	c := h.authedClient(t, org, "logs.read")
	var body struct {
		Hits []struct {
			ExecutionID string `json:"runId"`
			N           int64  `json:"n"`
		} `json:"hits"`
		NextCursor        string `json:"nextCursor"`
		Exhausted         bool   `json:"exhausted"`
		ScannedExecutions int    `json:"scannedRuns"`
	}
	url := h.srv.URL + "/api/v1/orgs/" + org + "/tasks/" + task + "/logs/search?q=match"
	if code := getJSON(t, c, url, &body); code != http.StatusOK {
		t.Fatalf("status = %d, want 200", code)
	}
	// Only the online runner's execution was grepped.
	if body.ScannedExecutions != 1 {
		t.Fatalf("scannedExecutions = %d, want 1", body.ScannedExecutions)
	}
	if len(body.Hits) != 1 || body.Hits[0].ExecutionID != "exec-b" {
		t.Fatalf("hits = %+v", body.Hits)
	}
	if !body.Exhausted || body.NextCursor != "" {
		t.Fatalf("exhausted=%v nextCursor=%q", body.Exhausted, body.NextCursor)
	}
	// The offline runner must never have been searched.
	for _, in := range h.search.inputs {
		if in.RunnerID == runnerOff {
			t.Fatalf("searched offline runner: %+v", in)
		}
	}
}

// TestTaskLogSearch_BudgetCursor fills the hit budget within the first
// execution and returns a cursor to resume inside it.
func TestTaskLogSearch_BudgetCursor(t *testing.T) {
	h := newHarness(t)
	const org, runner, task = "org-1", "runner-1", "task-1"
	h.seedRunner(org, runner)
	h.seedExecution(org, domain.Execution{ID: "exec-1", TaskID: task, RunnerID: runner, Status: domain.ExecutionStatusOK})
	h.reg.put(domain.RunnerConnection{RunnerID: runner, ID: "c1"})

	// One hit, not exhausted: the daemon has more than the budget allowed.
	h.search.result = logsearch.Result{
		Hits:      []msg.LogLine{{N: 5, Stream: "stdout", Text: "hit"}},
		NextLine:  5,
		Exhausted: false,
	}

	c := h.authedClient(t, org, "logs.read")
	var body struct {
		Hits       []json.RawMessage `json:"hits"`
		NextCursor string            `json:"nextCursor"`
		Exhausted  bool              `json:"exhausted"`
	}
	url := h.srv.URL + "/api/v1/orgs/" + org + "/tasks/" + task + "/logs/search?q=hit&limit=1"
	if code := getJSON(t, c, url, &body); code != http.StatusOK {
		t.Fatalf("status = %d, want 200", code)
	}
	if len(body.Hits) != 1 || body.Exhausted || body.NextCursor == "" {
		t.Fatalf("hits=%d exhausted=%v cursor=%q", len(body.Hits), body.Exhausted, body.NextCursor)
	}

	// Resuming with the returned cursor must re-target the same execution at the
	// daemon's nextLine.
	h.search.inputs = nil
	h.search.result = logsearch.Result{Hits: []msg.LogLine{}, Exhausted: true}
	url2 := h.srv.URL + "/api/v1/orgs/" + org + "/tasks/" + task + "/logs/search?q=hit&limit=1&cursor=" + body.NextCursor
	var body2 struct {
		Exhausted bool `json:"exhausted"`
	}
	if code := getJSON(t, c, url2, &body2); code != http.StatusOK {
		t.Fatalf("resume status = %d, want 200", code)
	}
	if !body2.Exhausted {
		t.Fatalf("resume not exhausted")
	}
	if got := h.search.inputs[0]; got.ExecutionID != "exec-1" || got.FromLine != 5 {
		t.Fatalf("resume input = %+v, want exec-1 fromLine=5", got)
	}
}

func TestLogSearch_RequiresLogsReadPerm(t *testing.T) {
	h := newHarness(t)
	const org, runner, exec = "org-1", "runner-1", "exec-1"
	h.seedRunner(org, runner)
	h.seedExecution(org, domain.Execution{ID: exec, TaskID: "task-1", RunnerID: runner, Status: domain.ExecutionStatusOK})

	c := h.authedClient(t, org, "tasks.read") // missing logs.read
	url := h.srv.URL + "/api/v1/orgs/" + org + "/runners/" + runner + "/runs/" + exec + "/logs/search?q=x"
	if code := getJSON(t, c, url, nil); code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", code)
	}
}
