package orgrepo

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/db/dbtest"
	"github.com/runwisp/station-backend/internal/domain"
)

// TestRunnerStationDispatch: unknown until the runner connects, then follows
// its newest connection's shell capability.
func TestRunnerStationDispatch(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	if _, err := r.InsertRunner(ctx, domain.Runner{ID: "r1", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	check := func(want *bool) {
		t.Helper()
		got, err := r.GetRunnerByID(ctx, "r1")
		if err != nil {
			t.Fatal(err)
		}
		list, err := r.ListRunnerPage(ctx, domain.RunnerListFilter{Limit: 10})
		if err != nil || len(list) != 1 {
			t.Fatalf("ListRunnerPage = %v, %v", list, err)
		}
		for _, v := range []*bool{got.StationDispatch, list[0].StationDispatch} {
			if (v == nil) != (want == nil) || (v != nil && *v != *want) {
				t.Fatalf("StationDispatch = %v, want %v", v, want)
			}
		}
	}
	connect := func(id string, at time.Time, caps string) {
		t.Helper()
		if err := r.InsertRunnerConnection(ctx, domain.RunnerConnection{ID: id, RunnerID: "r1", ConnectedAt: at, LastHeartbeat: at}, &caps); err != nil {
			t.Fatal(err)
		}
	}
	off, on := false, true
	t0 := time.UnixMilli(1_700_000_000_000)

	check(nil)
	connect("c1", t0, `{"Shell":{"Available":true}}`)
	check(&on)
	connect("c2", t0.Add(time.Minute), `{"Shell":{"Available":false,"Reason":"station dispatch disabled"}}`)
	check(&off)
}

// A taken runner ID is a conflict, not an opaque driver error.
func TestInsertRunnerDuplicateIsConflict(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	if _, err := r.InsertRunner(ctx, domain.Runner{ID: "r1", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.InsertRunner(ctx, domain.Runner{ID: "r1", Enabled: true}); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("second insert err = %v, want core.ErrConflict", err)
	}
}

// A runner's env and sealed secrets survive an update and a read.
func TestRunnerSecretsRoundTrip(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	in, err := r.InsertRunner(ctx, domain.Runner{ID: "r1", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	in.Env = map[string]string{"A": "1"}
	in.Secrets = map[string]string{"S": "v1:sealed"}
	if _, err := r.UpdateRunner(ctx, in); err != nil {
		t.Fatal(err)
	}
	got, err := r.GetRunnerByID(ctx, "r1")
	if err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(got.Env, in.Env) || !maps.Equal(got.Secrets, in.Secrets) {
		t.Fatalf("env %v secrets %v, want %v %v", got.Env, got.Secrets, in.Env, in.Secrets)
	}
}

// The runner page walks in id order, filters by search and live status, and
// counts each runner's live tasks; RunnerTaskCounts finds the tasks whose
// newest run failed.
func TestRunnerPageAndTaskCounts(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	exec := func(task, runner, id, status string) {
		t.Helper()
		dbtest.InsertExecution(t, r.db, map[string]any{"id": id, "task_id": task, "runner_id": runner, "status": status})
	}
	exec("t1", "r1", "E1", "err")
	exec("t1", "r1", "E2", "ok") // t1 recovered
	exec("t2", "r1", "E3", "ok")
	exec("t2", "r1", "E4", "timeout")
	exec("t3", "r1", "E5", "pending") // t3 queued, not failing
	dbtest.EnsureTask(t, r.db, "t3", "r1")
	dbtest.EnsureTask(t, r.db, "t4", "r2")
	if _, err := r.db.ExecContext(ctx, `UPDATE tasks SET enabled = 0 WHERE org_id = $1 AND id = 't3'`, dbtest.OrgID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.db.ExecContext(ctx, `UPDATE tasks SET deleted_at = 1 WHERE org_id = $1 AND id = 't4'`, dbtest.OrgID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.InsertRunner(ctx, domain.Runner{ID: "R3-off", Enabled: false}); err != nil {
		t.Fatal(err)
	}

	page := func(f domain.RunnerListFilter) []string {
		t.Helper()
		f.Limit = 10
		rs, err := r.ListRunnerPage(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		out := make([]string, len(rs))
		for i, x := range rs {
			out[i] = x.ID
		}
		return out
	}
	eq(t, page(domain.RunnerListFilter{}), []string{"R3-off", "r1", "r2"})
	eq(t, page(domain.RunnerListFilter{After: "R3-off"}), []string{"r1", "r2"})
	eq(t, page(domain.RunnerListFilter{Q: "r3"}), []string{"R3-off"})
	online := []string{"r2"}
	eq(t, page(domain.RunnerListFilter{Status: domain.RunnerStatusOnline, Online: online}), []string{"r2"})
	eq(t, page(domain.RunnerListFilter{Status: domain.RunnerStatusOffline, Online: online}), []string{"r1"})
	eq(t, page(domain.RunnerListFilter{Status: domain.RunnerStatusOffline}), []string{"r1", "r2"})
	eq(t, page(domain.RunnerListFilter{Status: domain.RunnerStatusDisabled}), []string{"R3-off"})
	if n, err := r.CountRunners(ctx, domain.RunnerListFilter{Status: domain.RunnerStatusOffline, Online: online}, 10); err != nil || n != 1 {
		t.Errorf("CountRunners(offline) = %d, %v", n, err)
	}
	if n, err := r.CountRunners(ctx, domain.RunnerListFilter{}, 2); err != nil || n != 2 {
		t.Errorf("CountRunners capped = %d, %v", n, err)
	}

	rs, err := r.ListRunnerPage(ctx, domain.RunnerListFilter{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if rs[1].TaskCount != 3 || rs[2].TaskCount != 0 {
		t.Errorf("task counts = %d, %d; want 3, 0 (a trashed task doesn't count)", rs[1].TaskCount, rs[2].TaskCount)
	}
	if rs[1].QueuedCount != 1 || rs[2].QueuedCount != 0 {
		t.Errorf("queued counts = %d, %d; want 1, 0 (only pending runs count)", rs[1].QueuedCount, rs[2].QueuedCount)
	}
	got, err := r.RunnerTaskCounts(ctx, "r1")
	if err != nil {
		t.Fatal(err)
	}
	if want := (domain.RunnerTaskCounts{Total: 3, Disabled: 1, Failing: 1, Queued: 1}); got != want {
		t.Errorf("RunnerTaskCounts = %+v, want %+v", got, want)
	}
}

// A runner's tokens and connections page newest first by keyset, ties on the
// time broken by the id, and the open filter keeps only open connections.
func TestRunnerTokenAndConnectionPages(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	if _, err := r.InsertRunner(ctx, domain.Runner{ID: "r1", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	t0 := time.UnixMilli(1_700_000_000_000)
	var wantTokens, wantConns, wantOpen []string
	for i := range 7 {
		at := t0.Add(time.Duration(i/2) * time.Minute) // pairs share a time
		hash := fmt.Sprintf("h%d", i)
		if _, err := r.InsertRunnerToken(ctx, domain.RunnerToken{Hash: hash, RunnerID: "r1", CreatedAt: at, ExpiresAt: at.Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
		id := fmt.Sprintf("c%d", i)
		if err := r.InsertRunnerConnection(ctx, domain.RunnerConnection{ID: id, RunnerID: "r1", ConnectedAt: at, LastHeartbeat: at}, nil); err != nil {
			t.Fatal(err)
		}
		if i%3 == 0 {
			if err := r.MarkRunnerConnectionDisconnected(ctx, id, at.Add(time.Second), ""); err != nil {
				t.Fatal(err)
			}
		} else {
			wantOpen = append([]string{id}, wantOpen...)
		}
		wantTokens = append([]string{hash}, wantTokens...)
		wantConns = append([]string{id}, wantConns...)
	}

	var got []string
	var after *domain.RunnerPageKey
	for range 10 {
		page, err := r.ListRunnerTokenPage(ctx, "r1", after, 3)
		if err != nil {
			t.Fatal(err)
		}
		for _, tk := range page {
			got = append(got, tk.Hash)
		}
		if len(page) < 3 {
			break
		}
		after = &domain.RunnerPageKey{At: page[2].CreatedAt, ID: page[2].Hash}
	}
	eq(t, got, wantTokens)

	walk := func(openOnly bool) []string {
		t.Helper()
		var out []string
		var after *domain.RunnerPageKey
		for range 10 {
			page, err := r.ListRunnerConnectionPage(ctx, "r1", openOnly, after, 2)
			if err != nil {
				t.Fatal(err)
			}
			for _, c := range page {
				out = append(out, c.ID)
			}
			if len(page) < 2 {
				return out
			}
			after = &domain.RunnerPageKey{At: page[1].ConnectedAt, ID: page[1].ID}
		}
		return out
	}
	eq(t, walk(false), wantConns)
	eq(t, walk(true), wantOpen)
	if n, err := r.CountRunnerConnections(ctx, "r1", true, 100); err != nil || n != len(wantOpen) {
		t.Errorf("CountRunnerConnections(open) = %d, %v", n, err)
	}
	if n, err := r.CountRunnerTokens(ctx, "r1", t0.Add(150*time.Second), 100); err != nil || n != 7 {
		t.Errorf("CountRunnerTokens(live) = %d, %v", n, err)
	}
	if n, err := r.CountRunnerTokens(ctx, "r1", t0.Add(62*time.Minute), 100); err != nil || n != 1 {
		t.Errorf("CountRunnerTokens(live later) = %d, %v", n, err)
	}
}
