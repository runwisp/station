package runnershandlers_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/testutil"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
)

func TestRunnerLiveConnections(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "*")
	do(t, c, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/runners",
		testutil.MustJSON(t, map[string]any{"id": "r"})).Body.Close()

	// Empty when nothing live.
	res := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/runners/r/connections/live", "")
	if res.StatusCode != http.StatusOK {
		t.Fatalf("live status = %d", res.StatusCode)
	}
	var empty struct {
		Connections []any `json:"connections"`
	}
	decode(t, res, &empty)
	if len(empty.Connections) != 0 {
		t.Fatalf("live conns = %d, want 0", len(empty.Connections))
	}

	// Seed two live connections in the registry; the endpoint returns both
	// straight from the registry (no DB read).
	now := time.Now().UTC().Truncate(time.Millisecond)
	h.live.put("org-1", "r", domain.RunnerConnection{ID: "c1", RunnerID: "r", ConnectedAt: now, LastHeartbeat: now})
	h.live.put("org-1", "r", domain.RunnerConnection{ID: "c2", RunnerID: "r", ConnectedAt: now, LastHeartbeat: now})

	res2 := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/runners/r/connections/live", "")
	if res2.StatusCode != http.StatusOK {
		t.Fatalf("live status = %d", res2.StatusCode)
	}
	var live struct {
		Connections []struct {
			ConnectionID string `json:"connectionId"`
		} `json:"connections"`
	}
	decode(t, res2, &live)
	if len(live.Connections) != 2 {
		t.Fatalf("live conns = %d, want 2", len(live.Connections))
	}
	if live.Connections[0].ConnectionID != "c1" {
		t.Errorf("conn[0] = %+v", live.Connections[0])
	}
}

func TestRunnerSystemStats(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "*")
	do(t, c, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/runners",
		testutil.MustJSON(t, map[string]any{"id": "r"})).Body.Close()

	// No snapshot yet → an empty list, never null.
	res := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/runners/r/system", "")
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", res.StatusCode)
	}
	var none map[string]json.RawMessage
	decode(t, res, &none)
	if string(none["daemons"]) != "[]" {
		t.Fatalf("expected daemons: [], got %s", none["daemons"])
	}

	// Seed one snapshot per daemon; the endpoint returns them straight from
	// the registry.
	now := time.Now().UTC().Truncate(time.Millisecond)
	h.live.putStats("org-1", "r", domain.SystemStats{
		ConnectionID: "c2", Fingerprint: "fp-2", InstanceName: "web two",
		CPUUsage: 33.3, MemUsage: 50, MemTotal: 16 << 30, MemUsed: 8 << 30,
		CPUCores: 8, Uptime: "2h", Version: "9.9.9", Host: "web-2", OS: "linux", Arch: "amd64",
		ReportedAt: now,
	}, domain.SystemStats{ConnectionID: "c1", Fingerprint: "fp-1", Host: "web-1", ReportedAt: now})
	res2 := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/runners/r/system", "")
	if res2.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", res2.StatusCode)
	}
	var got struct {
		Daemons []struct {
			ConnectionID string  `json:"connectionId"`
			Fingerprint  string  `json:"fingerprint"`
			InstanceName string  `json:"instanceName"`
			Host         string  `json:"host"`
			CPUUsage     float64 `json:"cpuUsage"`
			MemTotal     int64   `json:"memTotal"`
			CPUCores     int     `json:"cpuCores"`
			OS           string  `json:"os"`
		} `json:"daemons"`
	}
	decode(t, res2, &got)
	if len(got.Daemons) != 2 || got.Daemons[1].ConnectionID != "c1" || got.Daemons[1].Host != "web-1" {
		t.Fatalf("daemons = %+v", got.Daemons)
	}
	d := got.Daemons[0]
	if d.ConnectionID != "c2" || d.Fingerprint != "fp-2" || d.InstanceName != "web two" || d.Host != "web-2" ||
		d.CPUUsage != 33.3 || d.MemTotal != 16<<30 || d.CPUCores != 8 || d.OS != "linux" {
		t.Errorf("snapshot = %+v", d)
	}

	// The runners list carries the newest connection's snapshot.
	resList := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/runners", "")
	var list struct {
		Runners []struct {
			ID     string `json:"id"`
			System *struct {
				Host string `json:"host"`
			} `json:"system"`
		} `json:"runners"`
	}
	decode(t, resList, &list)
	if len(list.Runners) != 1 || list.Runners[0].System == nil || list.Runners[0].System.Host != "web-2" {
		t.Errorf("list = %+v", list.Runners)
	}

	// Unknown runner is a clean 404 (existence checked before the snapshot read).
	res3 := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/runners/nope/system", "")
	if res3.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown runner status = %d, want 404", res3.StatusCode)
	}
}

func TestRunnerSystemStats_MissingPermissionReturns403(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "tasks.read")
	res := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/runners/r/system", "")
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", res.StatusCode)
	}
}

// The live list says per daemon whether agent:restart reaches it, from the
// features its hello declared.
func TestLiveConnections_RestartFeature(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "*")
	now := time.Now().UTC()
	refusal := "daemon is not managed by a service manager; restart it manually"
	h.live.put("org-1", "r", domain.RunnerConnection{
		ID: "c1", RunnerID: "r", ConnectedAt: now, LastHeartbeat: now,
		Features: map[string]domain.BackendCapability{domain.FeatureAgentRestart: {Reason: &refusal}},
	})
	h.live.put("org-1", "r", domain.RunnerConnection{
		ID: "c2", RunnerID: "r", ConnectedAt: now, LastHeartbeat: now,
		Features: map[string]domain.BackendCapability{domain.FeatureAgentRestart: {Available: true}},
	})
	h.live.put("org-1", "r", domain.RunnerConnection{ID: "c3", RunnerID: "r", ConnectedAt: now, LastHeartbeat: now})

	res := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/runners/r/connections/live", "")
	var live struct {
		Connections []struct {
			Restart struct {
				Available bool   `json:"available"`
				Reason    string `json:"reason"`
			} `json:"restart"`
		} `json:"connections"`
	}
	decode(t, res, &live)
	if len(live.Connections) != 3 {
		t.Fatalf("live = %+v", live.Connections)
	}
	if r := live.Connections[0].Restart; r.Available || r.Reason != refusal {
		t.Errorf("refusing daemon: %+v", r)
	}
	if r := live.Connections[1].Restart; !r.Available {
		t.Errorf("capable daemon: %+v", r)
	}
	if r := live.Connections[2].Restart; r.Available || r.Reason == "" {
		t.Errorf("daemon without the feature: %+v", r)
	}
}

// Restart and upgrade return each daemon's answer; delivered is any ok, and
// reason is the first refusal when none accepted.
func TestAgentCommands_ReturnDaemonResults(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "*")
	do(t, c, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/runners",
		testutil.MustJSON(t, map[string]any{"id": "r"})).Body.Close()

	type body struct {
		Delivered bool   `json:"delivered"`
		Reason    string `json:"reason"`
		Results   []struct {
			ConnectionID string `json:"connectionId"`
			OK           bool   `json:"ok"`
			Code         string `json:"code"`
		} `json:"results"`
	}
	post := func(path, payload string) body {
		t.Helper()
		res := do(t, c, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/runners/r/"+path, payload)
		if res.StatusCode != http.StatusOK {
			t.Fatalf("%s status = %d", path, res.StatusCode)
		}
		var out body
		decode(t, res, &out)
		return out
	}

	// Offline: no results, not delivered.
	if got := post("restart", ""); got.Delivered || len(got.Results) != 0 {
		t.Fatalf("offline restart = %+v", got)
	}

	h.daemons.reply = msg.DaemonResultsReply{Results: []msg.DaemonResult{
		{ConnectionID: "c1", Code: msg.DaemonResultUnsupported, Message: "too old"},
	}}
	if got := post("restart", ""); got.Delivered || got.Reason != "too old" || len(got.Results) != 1 {
		t.Fatalf("refused restart = %+v", got)
	}

	h.daemons.reply.Results = append(h.daemons.reply.Results, msg.DaemonResult{ConnectionID: "c2", OK: true})
	if got := post("upgrade", `{"version":"1.9.0"}`); !got.Delivered || got.Reason != "" || len(got.Results) != 2 {
		t.Fatalf("upgrade = %+v", got)
	}
	last := h.daemons.reqs[len(h.daemons.reqs)-1]
	if last.Action != msg.RunnerAgentUpgrade || last.Version != "1.9.0" || last.RunnerID != "r" {
		t.Fatalf("upgrade request = %+v", last)
	}

	// A missing runner is a 404 before anything is sent.
	n := len(h.daemons.reqs)
	res := do(t, c, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/runners/nope/restart", "")
	res.Body.Close()
	if res.StatusCode != http.StatusNotFound || len(h.daemons.reqs) != n {
		t.Fatalf("missing runner: status %d, requests %d", res.StatusCode, len(h.daemons.reqs)-n)
	}
}
