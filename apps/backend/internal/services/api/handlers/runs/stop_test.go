package runshandlers_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/runwisp/station-backend/internal/testutil"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
)

// ---------- stop tests ----------

func TestStopHappyPath_PublishesStoppingIntent(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "*")
	h.seedRunner("org-1", "r")
	h.reg.put(domain.RunnerConnection{ID: "conn-fresh", RunnerID: "r"})
	h.seedExecution("org-1", domain.Execution{
		ID:       "exe-1",
		RunnerID: "r",
		Status:   domain.ExecutionStatusRunning,
	})

	res := do(t, c, http.MethodPost,
		h.srv.URL+"/api/v1/orgs/org-1/runners/r/runs/exe-1/stop", "{}", nil)
	defer res.Body.Close()
	if res.StatusCode != http.StatusAccepted {
		t.Fatalf("status = %d, want 202", res.StatusCode)
	}
	// The API publishes only the intent: the scheduler sends the runner the
	// stop once it won the guarded move to stopping. The queued copy is the
	// one that must land; default reason is manual-stop.
	if len(h.pub.reports) != 1 {
		t.Fatalf("queued reports=%d, want 1", len(h.pub.reports))
	}
	got := h.pub.reports[0]
	if got.ExecutionID != "exe-1" || got.OrgID != "org-1" ||
		got.Status != string(domain.ExecutionStatusStopping) || got.EndReason != string(domain.EndReasonManualStop) {
		t.Errorf("report: %+v", got)
	}
	// The best-effort twin lets SSE viewers converge.
	evs := h.events.Events()
	if len(evs) != 1 {
		t.Fatalf("events=%d, want 1", len(evs))
	}
	if evs[0].Topic != msg.TopicExecutionUpdate("org-1", "exe-1") {
		t.Errorf("event topic=%q", evs[0].Topic)
	}
	if ev, _ := evs[0].Payload.(msg.ExecutionUpdateEvent); ev.Status != string(domain.ExecutionStatusStopping) || ev.Reconciled {
		t.Errorf("event=%+v want stopping/reconciled=false", ev)
	}
}

// A pending row on an offline runner has nothing to abandon: it gets the
// stopping intent too, which the scheduler turns into stopped/manual-stop.
func TestStopPendingOfflineRunner_PublishesStoppingIntent(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "*")
	h.seedRunner("org-1", "r")
	h.seedExecution("org-1", domain.Execution{ID: "exe-1", RunnerID: "r", Status: domain.ExecutionStatusPending})

	res := do(t, c, http.MethodPost,
		h.srv.URL+"/api/v1/orgs/org-1/runners/r/runs/exe-1/stop", "{}", nil)
	defer res.Body.Close()
	if res.StatusCode != http.StatusAccepted {
		t.Fatalf("status = %d, want 202", res.StatusCode)
	}
	if len(h.pub.reports) != 1 || h.pub.reports[0].Status != string(domain.ExecutionStatusStopping) {
		t.Fatalf("queued reports=%+v want one stopping", h.pub.reports)
	}
}

func TestStopAlreadyTerminal_NoOp(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "*")
	h.seedRunner("org-1", "r")
	h.seedExecution("org-1", domain.Execution{
		ID:       "exe-1",
		RunnerID: "r",
		Status:   domain.ExecutionStatusOK,
	})
	res := do(t, c, http.MethodPost,
		h.srv.URL+"/api/v1/orgs/org-1/runners/r/runs/exe-1/stop", "{}", nil)
	defer res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", res.StatusCode)
	}
	if len(h.pub.reports) != 0 {
		t.Errorf("expected zero queued reports, got %d", len(h.pub.reports))
	}
	if len(h.events.Events()) != 0 {
		t.Errorf("expected zero update events for terminal stop")
	}
}

// A daemon keeps its runs across a reconnect, so a stop while its socket is
// momentarily gone must still reach it: the intent is "stopping" (the stop
// command waits for the daemon; the stop deadline ends the row if it never
// comes back), never an immediate terminal that frees the slot of a run that
// keeps going.
func TestStopNoLiveConnection_StillStops(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "*")
	h.seedRunner("org-1", "r")
	h.seedExecution("org-1", domain.Execution{
		ID:       "exe-1",
		RunnerID: "r",
		Status:   domain.ExecutionStatusRunning,
	})
	res := do(t, c, http.MethodPost,
		h.srv.URL+"/api/v1/orgs/org-1/runners/r/runs/exe-1/stop", "{}", nil)
	defer res.Body.Close()
	if res.StatusCode != http.StatusAccepted {
		t.Fatalf("status = %d, want 202", res.StatusCode)
	}
	if len(h.pub.reports) != 1 || h.pub.reports[0].Status != string(domain.ExecutionStatusStopping) {
		t.Errorf("queued reports=%+v want one stopping", h.pub.reports)
	}
}

func TestStopMissingExecutionReturns404(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "*")
	h.seedRunner("org-1", "r")
	res := do(t, c, http.MethodPost,
		h.srv.URL+"/api/v1/orgs/org-1/runners/r/runs/missing/stop", "{}", nil)
	defer res.Body.Close()
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", res.StatusCode)
	}
}

func TestStopExecutionRunnerMismatchReturns404(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "*")
	h.seedRunner("org-1", "r1")
	h.seedRunner("org-1", "r2")
	h.seedExecution("org-1", domain.Execution{ID: "exe-1", RunnerID: "r2"})
	res := do(t, c, http.MethodPost,
		h.srv.URL+"/api/v1/orgs/org-1/runners/r1/runs/exe-1/stop", "{}", nil)
	defer res.Body.Close()
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", res.StatusCode)
	}
}

func TestStopCustomReasonPropagates(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "*")
	h.seedRunner("org-1", "r")
	h.reg.put(domain.RunnerConnection{ID: "conn-1", RunnerID: "r"})
	h.seedExecution("org-1", domain.Execution{
		ID:       "exe-1",
		RunnerID: "r",
		Status:   domain.ExecutionStatusRunning,
	})
	body := testutil.MustJSON(t, map[string]any{"reason": "user-cancelled"})
	res := do(t, c, http.MethodPost,
		h.srv.URL+"/api/v1/orgs/org-1/runners/r/runs/exe-1/stop", body, nil)
	defer res.Body.Close()
	if res.StatusCode != http.StatusAccepted {
		t.Fatalf("status = %d, want 202", res.StatusCode)
	}
	if len(h.pub.reports) != 1 || h.pub.reports[0].EndReason != "user-cancelled" {
		t.Errorf("stop reason: %+v", h.pub.reports)
	}
}

// A manual run carries its user to the scheduler's insert, and a stop records
// its user on the row; through an API token, that is the token's creator.
func TestManualRunAndStopRecordActor(t *testing.T) {
	h := newHarness(t)
	h.seedRunner("org-1", "r")
	h.seedTask("org-1", "r", "t")
	h.reg.put(domain.RunnerConnection{ID: "conn", RunnerID: "r"})
	bearer := map[string]string{"Authorization": "Bearer " + testAPIToken}

	for _, tc := range []struct {
		name    string
		client  *http.Client
		headers map[string]string
		want    string
	}{
		{"session", h.authedClient(t, "org-1", "*"), nil, "user-1"},
		{"api token", http.DefaultClient, bearer, "token-owner"},
	} {
		res := do(t, tc.client, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/runners/r/tasks/t/dispatch", "{}", tc.headers)
		res.Body.Close()
		if res.StatusCode != http.StatusAccepted {
			t.Fatalf("%s: dispatch status %d", tc.name, res.StatusCode)
		}
		if got := h.pub.enqueues[len(h.pub.enqueues)-1].UserID; got != tc.want {
			t.Errorf("%s: enqueue UserID = %q, want %q", tc.name, got, tc.want)
		}

		execID := "exe-" + tc.want
		h.seedExecution("org-1", domain.Execution{ID: execID, RunnerID: "r", Status: domain.ExecutionStatusRunning})
		res = do(t, tc.client, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/runners/r/runs/"+execID+"/stop", "{}", tc.headers)
		res.Body.Close()
		if res.StatusCode != http.StatusAccepted {
			t.Fatalf("%s: stop status %d", tc.name, res.StatusCode)
		}
		store, _, _ := h.repo.Open(context.Background(), "org-1")
		e, _ := store.GetExecutionByID(context.Background(), execID)
		if e.StoppedByUserID == nil || *e.StoppedByUserID != tc.want {
			t.Errorf("%s: StoppedByUserID = %v, want %q", tc.name, e.StoppedByUserID, tc.want)
		}
	}
}
