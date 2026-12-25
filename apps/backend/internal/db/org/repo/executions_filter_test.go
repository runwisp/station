package orgrepo

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/db/dbtest"
	"github.com/runwisp/station-backend/internal/domain"
)

func TestMain(m *testing.M) { dbtest.Main(m) }

// openOrgSchemaRepo returns a Repo on a fresh, migrated org schema (nil
// metrics registry).
func openOrgSchemaRepo(t *testing.T) *Repo {
	t.Helper()
	return New(dbtest.Org(t), dbtest.OrgID, nil)
}

// seedExec inserts an execution of task t1 on runner r1 with the fields the
// filter/sort exercise. A nil exitCode stores SQL NULL.
func seedExec(t *testing.T, r *Repo, id, status string, startedAt int64, exitCode *int64) {
	t.Helper()
	dbtest.InsertExecution(t, r.db, map[string]any{
		"id": id, "status": status, "started_at": startedAt, "finished_at": startedAt + 100,
		"exit_code": exitCode, "updated_at": startedAt, "created_at": startedAt,
	})
}

func ids(execs []domain.Execution) []string {
	out := make([]string, len(execs))
	for i, e := range execs {
		out[i] = e.ID
	}
	return out
}

func eq(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("ids = %v, want %v", got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("ids = %v, want %v", got, want)
		}
	}
}

// ids sort lexically the same as their started_at rank, as ULIDs would.
func TestListExecutionsFiltered(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	c0, c2, c5 := int64(0), int64(2), int64(5)
	seedExec(t, r, "e1", "ok", 1000, &c0)
	seedExec(t, r, "e2", "err", 2000, &c5)
	seedExec(t, r, "e3", "ok", 3000, &c2)
	seedExec(t, r, "e4", "err", 5000, nil)

	page := domain.ExecutionListFilter{Limit: 100}

	t.Run("status filter narrows + count matches", func(t *testing.T) {
		f := page
		f.Status = "ok"
		got, err := r.ListExecutionsByTaskID(ctx, "t1", f)
		if err != nil {
			t.Fatal(err)
		}
		// the default order is newest first: e3 before e1
		eq(t, ids(got), []string{"e3", "e1"})
		f.TaskID = "t1"
		n, err := r.CountExecutionsFiltered(ctx, f, 100)
		if err != nil {
			t.Fatal(err)
		}
		if n != 2 {
			t.Fatalf("count = %d, want 2", n)
		}
	})

	t.Run("count is unfiltered total when no filter", func(t *testing.T) {
		n, err := r.CountExecutionsFiltered(ctx, domain.ExecutionListFilter{TaskID: "t1"}, 100)
		if err != nil {
			t.Fatal(err)
		}
		if n != 4 {
			t.Fatalf("count = %d, want 4", n)
		}
	})

	t.Run("count scopes to task and runner", func(t *testing.T) {
		// Same filters, foreign task/runner: must not leak into scoped totals.
		dbtest.InsertExecution(t, r.db, map[string]any{
			"id": "x1", "task_id": "t2", "runner_id": "r2", "status": "ok", "started_at": int64(4000),
			"updated_at": int64(4000), "created_at": int64(4000),
		})
		t.Cleanup(func() { _, _ = r.db.ExecContext(ctx, `DELETE FROM executions WHERE id = 'x1'`) })
		for _, tc := range []struct {
			f    domain.ExecutionListFilter
			want int
		}{
			{domain.ExecutionListFilter{TaskID: "t1"}, 4},
			{domain.ExecutionListFilter{RunnerID: "r1"}, 4},
			{domain.ExecutionListFilter{TaskID: "t2"}, 1},
			{domain.ExecutionListFilter{RunnerID: "r2", Status: "ok"}, 1},
			{domain.ExecutionListFilter{RunnerID: "r1", Status: "ok"}, 2},
			{domain.ExecutionListFilter{TaskID: "t1", RunnerID: "r2"}, 0},
			{domain.ExecutionListFilter{}, 5},
		} {
			n, err := r.CountExecutionsFiltered(ctx, tc.f, 100)
			if err != nil {
				t.Fatal(err)
			}
			if n != tc.want {
				t.Fatalf("count(%+v) = %d, want %d", tc.f, n, tc.want)
			}
		}
	})

	t.Run("created order both ways", func(t *testing.T) {
		got, err := r.ListExecutionsByTaskID(ctx, "t1", page)
		if err != nil {
			t.Fatal(err)
		}
		eq(t, ids(got), []string{"e4", "e3", "e2", "e1"})

		asc := page
		asc.Asc = true
		got, err = r.ListExecutionsByTaskID(ctx, "t1", asc)
		if err != nil {
			t.Fatal(err)
		}
		eq(t, ids(got), []string{"e1", "e2", "e3", "e4"})
	})

	t.Run("a page resumes after its cursor", func(t *testing.T) {
		f := page
		f.Asc, f.Limit, f.After = true, 2, &domain.RunListKey{ID: "e1"}
		got, err := r.ListExecutionsByTaskID(ctx, "t1", f)
		if err != nil {
			t.Fatal(err)
		}
		eq(t, ids(got), []string{"e2", "e3"})
	})

	t.Run("duration order, unfinished as the shortest", func(t *testing.T) {
		if _, err := r.db.ExecContext(ctx, `UPDATE executions SET finished_at = CASE id
			WHEN 'e1' THEN 1400 WHEN 'e2' THEN 2100 WHEN 'e3' THEN NULL WHEN 'e4' THEN 5250 END
			WHERE id IN ('e1', 'e2', 'e3', 'e4')`); err != nil {
			t.Fatal(err)
		}
		f := page
		f.Sort = domain.RunSortDuration
		got, err := r.ListExecutionsByTaskID(ctx, "t1", f)
		if err != nil {
			t.Fatal(err)
		}
		eq(t, ids(got), []string{"e1", "e4", "e2", "e3"})
		key := got[1].ListKey()
		f.After, f.Limit = &key, 2
		got, err = r.ListExecutionsByTaskID(ctx, "t1", f)
		if err != nil {
			t.Fatal(err)
		}
		eq(t, ids(got), []string{"e2", "e3"})
		f.Asc, f.After, f.Limit = true, nil, 100
		got, err = r.ListExecutionsByTaskID(ctx, "t1", f)
		if err != nil {
			t.Fatal(err)
		}
		eq(t, ids(got), []string{"e3", "e2", "e4", "e1"})
	})

	t.Run("deletedOnly toggles trash vs live", func(t *testing.T) {
		seedExec(t, r, "e5", "ok", 9000, &c0)
		if _, err := r.db.ExecContext(ctx, `UPDATE executions SET deleted_at = 12345 WHERE id = 'e5'`); err != nil {
			t.Fatal(err)
		}

		live, err := r.ListExecutionsByTaskID(ctx, "t1", page)
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range ids(live) {
			if id == "e5" {
				t.Fatalf("live list must exclude the soft-deleted row, got %v", ids(live))
			}
		}

		trash := page
		trash.DeletedOnly = true
		got, err := r.ListExecutionsByTaskID(ctx, "t1", trash)
		if err != nil {
			t.Fatal(err)
		}
		eq(t, ids(got), []string{"e5"})

		trash.TaskID = "t1"
		n, err := r.CountExecutionsFiltered(ctx, trash, 100)
		if err != nil {
			t.Fatal(err)
		}
		if n != 1 {
			t.Fatalf("trash count = %d, want 1", n)
		}
	})
}

func TestMarkExecutionTerminalIfActiveStoresReport(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	seedExec(t, r, "e1", "running", 1000, nil)
	report := domain.TerminalReport{IsFailure: new(false), PeakMemoryBytes: new(int64(4096)), CPUTimeMs: new(int64(250))}
	rows, err := r.MarkExecutionTerminalIfActive(ctx, "e1", domain.ExecutionStatusErr, nil, new(3), nil, nil, nil, report, time.UnixMilli(2000))
	if err != nil || rows != 1 {
		t.Fatalf("mark terminal: rows=%d err=%v", rows, err)
	}
	got, err := r.GetExecutionByID(ctx, "e1")
	if err != nil {
		t.Fatal(err)
	}
	if got.IsFailure == nil || *got.IsFailure || got.PeakMemoryBytes == nil || *got.PeakMemoryBytes != 4096 || got.CPUTimeMs == nil || *got.CPUTimeMs != 250 {
		t.Fatalf("report = %+v", got.TerminalReport)
	}
	listed, err := r.ListExecutionsByTaskID(ctx, "t1", domain.ExecutionListFilter{Limit: 10})
	if err != nil || len(listed) != 1 || listed[0].TerminalReport.CPUTimeMs == nil {
		t.Fatalf("list report: %+v err=%v", listed, err)
	}
}

// A reconciler that won the terminal race leaves the report NULL; the daemon's
// late log-attach update fills it in.
func TestAttachExecutionLogArchiveFillsMissingReport(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	seedExec(t, r, "e1", "running", 1000, nil)
	if _, err := r.MarkExecutionTerminalIfActive(ctx, "e1", domain.ExecutionStatusTimeout, nil, nil, nil, nil, nil, domain.TerminalReport{}, time.UnixMilli(2000)); err != nil {
		t.Fatal(err)
	}
	report := domain.TerminalReport{IsFailure: new(true), PeakMemoryBytes: new(int64(1 << 20)), CPUTimeMs: new(int64(9))}
	if rows, err := r.AttachExecutionLogArchive(ctx, "e1", "logs/e1", 10, report, time.UnixMilli(3000)); err != nil || rows != 1 {
		t.Fatalf("attach: rows=%d err=%v", rows, err)
	}
	got, err := r.GetExecutionByID(ctx, "e1")
	if err != nil {
		t.Fatal(err)
	}
	if got.IsFailure == nil || !*got.IsFailure || got.PeakMemoryBytes == nil || *got.PeakMemoryBytes != 1<<20 || got.CPUTimeMs == nil || *got.CPUTimeMs != 9 {
		t.Fatalf("report = %+v", got.TerminalReport)
	}
}

// A later run page seeks its index past the cursor in every scope and sort:
// no sort step, no walk from the newest run.
func TestRunPageSeeksItsIndex(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	seedExec(t, r, "e1", "ok", 1000, nil)
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback() //nolint:errcheck
	// The table is small enough that a scan would win on cost; take that
	// choice away so the plan shows whether an index serves the order.
	if _, err := tx.ExecContext(ctx, "SET LOCAL enable_seqscan = off; SET LOCAL enable_sort = off"); err != nil {
		t.Fatal(err)
	}
	after := &domain.RunListKey{DurationMs: 100, ID: "e1"}
	for _, c := range []struct {
		name  string
		f     domain.ExecutionListFilter
		index string
	}{
		{"org created", domain.ExecutionListFilter{}, "executions_pkey"},
		{"task created", domain.ExecutionListFilter{TaskID: "t1"}, "idx_executions_task"},
		{"runner created", domain.ExecutionListFilter{RunnerID: "r1", Asc: true}, "idx_executions_runner"},
		{"org duration", domain.ExecutionListFilter{Sort: domain.RunSortDuration}, "idx_executions_org_duration"},
		{"task duration", domain.ExecutionListFilter{TaskID: "t1", Sort: domain.RunSortDuration}, "idx_executions_task_duration"},
		{"runner duration", domain.ExecutionListFilter{RunnerID: "r1", Sort: domain.RunSortDuration, Asc: true}, "idx_executions_runner_duration"},
	} {
		c.f.After, c.f.Limit = after, 20
		query, args := runPageQuery(dbtest.OrgID, c.f)
		rows, err := tx.QueryContext(ctx, "EXPLAIN "+query, args...)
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
		text := strings.Join(plan, "\n")
		if !strings.Contains(text, c.index+" ") || strings.Contains(text, "Sort") || !strings.Contains(text, "Index Cond") {
			t.Errorf("%s plan:\n%s", c.name, text)
		}
	}
}

// A run that never started is dated by its creation, so the date filter finds
// skipped and queued runs too.
func TestDateFilter_RunsThatNeverStarted(t *testing.T) {
	r := openOrgSchemaRepo(t)
	seedExec(t, r, "ran", "ok", 2000, nil)
	for id, at := range map[string]int64{"skipped": 2500, "earlier": 500} {
		dbtest.InsertExecution(t, r.db, map[string]any{"id": id, "status": "skip", "created_at": at})
	}
	f := domain.ExecutionListFilter{FromMS: 1000, ToMS: 3000, Limit: 10}
	got, err := r.ListExecutions(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, id := range ids(got) {
		found[id] = true
	}
	if len(got) != 2 || !found["ran"] || !found["skipped"] {
		t.Fatalf("got %v, want ran and skipped", ids(got))
	}
}
