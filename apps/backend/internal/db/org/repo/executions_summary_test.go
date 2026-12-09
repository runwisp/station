package orgrepo

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/runwisp/station-backend/internal/db/dbtest"
	"github.com/runwisp/station-backend/internal/domain"
)

// TestSummarizeExecutionsWindow: outcome counts cover only rows whose ULID id
// falls inside the window, while pending and in-flight rows count at any age.
func TestSummarizeExecutionsWindow(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	now := time.UnixMilli(1_800_000_000_000)
	since := now.Add(-24 * time.Hour)
	old := now.Add(-72 * time.Hour)
	recent := now.Add(-time.Hour)

	for _, id := range []string{"r1", "r2"} {
		if _, err := r.db.ExecContext(ctx, `INSERT INTO runners (org_id, id, updated_at) VALUES ($1, $2, 0)`, dbtest.OrgID, id); err != nil {
			t.Fatal(err)
		}
	}
	seed := func(at time.Time, runner, status string, finishedAt int64, deleted bool) {
		t.Helper()
		id := ulid.MustNew(ulid.Timestamp(at), ulid.DefaultEntropy()).String()
		var deletedAt *int64
		if deleted {
			deletedAt = &finishedAt
		}
		dbtest.InsertExecution(t, r.db, map[string]any{
			"id": id, "runner_id": runner, "status": status, "started_at": at.UnixMilli(),
			"finished_at": finishedAt, "created_at": int64(0), "deleted_at": deletedAt,
		})
	}
	// Outside the window: must not move the outcome counts.
	seed(old, "r1", "ok", old.UnixMilli()+500, false)
	seed(old, "r1", "err", old.UnixMilli()+500, false)
	// Old but still live: always counted.
	seed(old, "r1", "pending", 0, false)
	seed(old, "r2", "running", 0, false)
	// Inside the window.
	seed(recent, "r1", "ok", recent.UnixMilli()+2000, false)
	seed(recent, "r1", "ok", recent.UnixMilli()+6000, false)
	seed(recent, "r2", "timeout", recent.UnixMilli()+3000, false)
	seed(recent, "r1", "stopped", recent.UnixMilli()+100, false)
	seed(recent, "r1", "dispatched", 0, false)
	seed(recent, "r2", "pending", 0, false)
	seed(recent, "r1", "ok", recent.UnixMilli()+9000, true) // soft-deleted

	s, err := r.SummarizeExecutions(ctx, since, domain.ExecutionSummaryFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if s.Total != 6 || s.Succeeded != 2 || s.Failed != 1 || s.Active != 2 || s.Pending != 2 {
		t.Fatalf("summary = total %d ok %d fail %d active %d pending %d; want 6/2/1/2/2",
			s.Total, s.Succeeded, s.Failed, s.Active, s.Pending)
	}
	if s.LastFailureAt == nil || s.LastFailureAt.UnixMilli() != recent.UnixMilli()+3000 {
		t.Fatalf("lastFailureAt = %v, want the in-window timeout", s.LastFailureAt)
	}
	if s.AvgSuccessDurationMs == nil || *s.AvgSuccessDurationMs != 4000 {
		t.Fatalf("avgSuccessDurationMs = %v, want 4000 (in-window runs only)", s.AvgSuccessDurationMs)
	}
	if s.MedianSuccessDurationMs == nil || *s.MedianSuccessDurationMs != 2000 {
		t.Fatalf("medianSuccessDurationMs = %v, want 2000", s.MedianSuccessDurationMs)
	}
	if s.LastSuccessAt == nil || s.LastSuccessAt.UnixMilli() != recent.UnixMilli()+6000 {
		t.Fatalf("lastSuccessAt = %v, want the newest in-window ok run", s.LastSuccessAt)
	}

	// One runner's runs, in the window and live, its service runs left out;
	// its scope narrows the same way.
	dbtest.InsertExecution(t, r.db, map[string]any{
		"id": ulid.MustNew(ulid.Timestamp(recent), ulid.DefaultEntropy()).String(), "runner_id": "r1",
		"status": "crashed", "triggered_by": "v", "finished_at": recent.UnixMilli() + 50,
	})
	if s, err = r.SummarizeExecutions(ctx, since, domain.ExecutionSummaryFilter{RunnerID: "r1"}); err != nil || s.Failed != 1 {
		t.Fatalf("r1 with services: summary = %+v (err %v), want the crashed service run", s, err)
	}
	for _, f := range []domain.ExecutionSummaryFilter{
		{RunnerID: "r1", NoServices: true},
		{Scope: &domain.TaskScope{RunnerIDs: []string{"r1"}}, NoServices: true},
	} {
		s, err = r.SummarizeExecutions(ctx, since, f)
		if err != nil {
			t.Fatal(err)
		}
		if s.Total != 4 || s.Succeeded != 2 || s.Failed != 0 || s.Active != 1 || s.Pending != 1 || s.LastFailureAt != nil {
			t.Fatalf("%+v: summary = %+v; want total 4, ok 2, no failure, active 1, pending 1", f, s)
		}
	}
	// One task's copies on several runners add up.
	dbtest.InsertExecution(t, r.db, map[string]any{
		"id": ulid.MustNew(ulid.Timestamp(recent), ulid.DefaultEntropy()).String(), "task_id": "t2", "runner_id": "r2",
		"status": "ok", "started_at": recent.UnixMilli(), "finished_at": recent.UnixMilli() + 1000,
	})
	for ids, want := range map[string]int64{"t2": 1, "t1,t2": 3} {
		s, err = r.SummarizeExecutions(ctx, since, domain.ExecutionSummaryFilter{TaskIDs: strings.Split(ids, ",")})
		if err != nil || s.Succeeded != want {
			t.Fatalf("tasks %s: summary = %+v (err %v), want %d succeeded", ids, s, err, want)
		}
	}
	s, err = r.SummarizeExecutions(ctx, since, domain.ExecutionSummaryFilter{TaskIDs: []string{"nope"}})
	if err != nil || s.Total != 0 || s.Active != 0 || s.Pending != 0 || s.MedianSuccessDurationMs != nil {
		t.Fatalf("unknown task: summary = %+v (err %v), want empty", s, err)
	}
}

// The task and runner rollups seek their own index rather than read the
// org's whole window.
func TestSummarizeExecutionsSeeksItsIndex(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	conn, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Rollback() //nolint:errcheck
	// 20000 runs of 200 tasks on 20 runners, analyzed, so the plans follow
	// real selectivity; the window holds the newest 1000.
	for _, q := range []string{
		`INSERT INTO runners (org_id, id, updated_at) SELECT $1, 'r' || g, 0 FROM generate_series(1, 20) g`,
		`INSERT INTO tasks (org_id, id, runner_id, name, updated_at)
		 SELECT $1, 't' || g, 'r' || (g % 20 + 1), 'task' || g, 0 FROM generate_series(1, 200) g`,
		`INSERT INTO executions (org_id, id, task_id, runner_id, status, triggered_by, updated_at, task_counter, started_at, finished_at)
		 SELECT $1, lpad(g::text, 26, '0'), 't' || (g % 200 + 1), 'r' || ((g % 200 + 1) % 20 + 1),
		     CASE WHEN g % 400 = 0 THEN 'pending' ELSE 'ok' END, 'm', g, g / 200 + 1, g, g + 10
		 FROM generate_series(1, 20000) g`,
	} {
		if _, err := conn.ExecContext(ctx, q, dbtest.OrgID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := conn.ExecContext(ctx, "ANALYZE executions"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		f     domain.ExecutionSummaryFilter
		index string
	}{
		{domain.ExecutionSummaryFilter{}, "executions_pkey"},
		{domain.ExecutionSummaryFilter{TaskIDs: []string{"t1"}}, "idx_executions_task "},
		{domain.ExecutionSummaryFilter{RunnerID: "r1"}, "idx_executions_runner "},
	} {
		query, args := summaryQuery(dbtest.OrgID, fmt.Sprintf("%026d", 19000), c.f)
		rows, err := conn.QueryContext(ctx, "EXPLAIN "+query, args...)
		if err != nil {
			t.Fatal(err)
		}
		var plan []string
		for rows.Next() {
			var line string
			if err := rows.Scan(&line); err != nil {
				t.Fatal(err)
			}
			plan = append(plan, line)
		}
		rows.Close()
		if text := strings.Join(plan, "\n"); !strings.Contains(text, c.index) {
			t.Errorf("%+v plan lacks %s:\n%s", c.f, c.index, text)
		}
	}
}

func TestULIDLowerBoundOrdersByTime(t *testing.T) {
	at := time.UnixMilli(1_800_000_000_000)
	bound := ulidLowerBound(at)
	minted := ulid.MustNew(ulid.Timestamp(at), ulid.DefaultEntropy()).String()
	before := ulid.MustNew(ulid.Timestamp(at.Add(-time.Millisecond)), ulid.DefaultEntropy()).String()
	if bound > minted || before >= bound {
		t.Fatalf("bound %s must sit between %s (1ms earlier) and %s (same ms)", bound, before, minted)
	}
	if !strings.HasSuffix(bound, strings.Repeat("0", 16)) {
		t.Fatalf("bound %s must carry zero entropy", bound)
	}
}

// TestCountExecutionsByHour: rows group by the UTC hour of started_at (or
// created_at when unstarted), window-bounded by id, soft-deleted rows out.
func TestCountExecutionsByHour(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	h0 := time.UnixMilli(1_800_000_000_000).UTC().Truncate(time.Hour)
	if _, err := r.db.ExecContext(ctx, `INSERT INTO runners (org_id, id, updated_at) VALUES ($1, 'r1', 0)`, dbtest.OrgID); err != nil {
		t.Fatal(err)
	}
	seed := func(enqueued time.Time, started *int64, status string, deleted bool) {
		t.Helper()
		var deletedAt *int64
		if deleted {
			deletedAt = new(int64)
		}
		dbtest.InsertExecution(t, r.db, map[string]any{
			"id": ulid.MustNew(ulid.Timestamp(enqueued), ulid.DefaultEntropy()).String(), "runner_id": "r1",
			"status": status, "started_at": started, "created_at": enqueued.UnixMilli(), "deleted_at": deletedAt,
		})
	}
	ms := func(t time.Time) *int64 { v := t.UnixMilli(); return &v }
	seed(h0.Add(-time.Minute), ms(h0.Add(time.Minute)), "ok", false) // enqueued before the bound: out
	seed(h0.Add(time.Minute), ms(h0.Add(2*time.Minute)), "ok", false)
	seed(h0.Add(time.Minute), ms(h0.Add(59*time.Minute)), "crashed", false)
	seed(h0.Add(time.Minute), ms(h0.Add(3*time.Minute)), "ok", true) // soft-deleted
	seed(h0.Add(50*time.Minute), ms(h0.Add(61*time.Minute)), "err", false)
	seed(h0.Add(62*time.Minute), ms(h0.Add(63*time.Minute)), "stopped", false)
	seed(h0.Add(3*time.Hour), nil, "pending", false) // unstarted: its enqueue hour

	got, err := r.CountExecutionsByHour(ctx, h0, domain.ExecutionSummaryFilter{})
	if err != nil {
		t.Fatal(err)
	}
	want := []domain.ExecutionHour{
		{Start: h0, Succeeded: 1, Failed: 1},
		{Start: h0.Add(time.Hour), Failed: 1, Other: 1},
		{Start: h0.Add(3 * time.Hour), Other: 1},
	}
	if len(got) != len(want) {
		t.Fatalf("hours = %+v, want %+v", got, want)
	}
	for i := range want {
		g, w := got[i], want[i]
		if !g.Start.Equal(w.Start) || g.Succeeded != w.Succeeded || g.Failed != w.Failed || g.Other != w.Other {
			t.Errorf("hours[%d] = %+v, want %+v", i, g, w)
		}
	}
	// The hours narrow like the rollup.
	if got, err := r.CountExecutionsByHour(ctx, h0, domain.ExecutionSummaryFilter{TaskIDs: []string{"nope"}}); err != nil || len(got) != 0 {
		t.Fatalf("unknown task: hours = %+v (err %v), want none", got, err)
	}
}
