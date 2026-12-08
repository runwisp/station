package orgrepo

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/db/dbtest"
	"github.com/runwisp/station-backend/internal/domain"
)

func seedScoped(t *testing.T, r *Repo, id, taskID, runnerID, status string, startedAt int64) {
	t.Helper()
	dbtest.InsertExecution(t, r.db, map[string]any{
		"id": id, "task_id": taskID, "runner_id": runnerID, "status": status, "started_at": startedAt,
		"finished_at": startedAt + 100, "updated_at": startedAt, "created_at": startedAt,
	})
}

func TestListExecutionsOrgWide(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	seedScoped(t, r, "e1", "t1", "r1", "ok", 1000)
	seedScoped(t, r, "e2", "t2", "r1", "err", 2000)
	seedScoped(t, r, "e3", "t1", "r2", "ok", 3000)
	seedScoped(t, r, "e4", "t2", "r2", "ok", 4000)

	page := domain.ExecutionListFilter{Limit: 100}
	cases := []struct {
		name string
		mod  func(*domain.ExecutionListFilter)
		want []string
	}{
		{"all newest first", func(*domain.ExecutionListFilter) {}, []string{"e4", "e3", "e2", "e1"}},
		{"runner narrows", func(f *domain.ExecutionListFilter) { f.RunnerID = "r1" }, []string{"e2", "e1"}},
		{"task narrows", func(f *domain.ExecutionListFilter) { f.TaskID = "t1" }, []string{"e3", "e1"}},
		{"several tasks", func(f *domain.ExecutionListFilter) { f.TaskIDs = []string{"t1", "t2"}; f.RunnerID = "r2" }, []string{"e4", "e3"}},
		{"one of several tasks", func(f *domain.ExecutionListFilter) { f.TaskIDs = []string{"t2", "t9"} }, []string{"e4", "e2"}},
		{"runner+task+status", func(f *domain.ExecutionListFilter) { f.RunnerID, f.TaskID, f.Status = "r2", "t2", "ok" }, []string{"e4"}},
		{"date range", func(f *domain.ExecutionListFilter) { f.FromMS, f.ToMS = 2000, 3000 }, []string{"e3", "e2"}},
		{"sort asc", func(f *domain.ExecutionListFilter) { f.Asc = true }, []string{"e1", "e2", "e3", "e4"}},
		{"after+limit", func(f *domain.ExecutionListFilter) { f.After, f.Limit = &domain.RunListKey{ID: "e4"}, 2 }, []string{"e3", "e2"}},
		{"scope: task or runner", func(f *domain.ExecutionListFilter) {
			f.Scope = &domain.TaskScope{TaskIDs: []string{"t1"}, RunnerIDs: []string{"r1"}}
		}, []string{"e3", "e2", "e1"}},
		{"empty scope", func(f *domain.ExecutionListFilter) { f.Scope = &domain.TaskScope{} }, nil},
	}
	dbtest.EnsureTask(t, r.db, "t1", "r1")
	if got, err := r.ListExecutions(ctx, domain.ExecutionListFilter{TaskID: "t1", Limit: 1}); err != nil || got[0].TaskName != "t1" {
		t.Fatalf("listed run carries task name %q (err %v), want t1", got[0].TaskName, err)
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := page
			c.mod(&f)
			got, err := r.ListExecutions(ctx, f)
			if err != nil {
				t.Fatal(err)
			}
			eq(t, ids(got), c.want)
		})
	}

	// Count ignores order, limit and cursor but honors every predicate.
	f := page
	f.After, f.Limit, f.RunnerID = &domain.RunListKey{ID: "e9"}, 1, "r1"
	if n, err := r.CountExecutionsFiltered(ctx, f, 100); err != nil || n != 2 {
		t.Fatalf("count = %d, %v; want 2", n, err)
	}
	// The limit caps the count (the list total's "10,000+" ceiling).
	if n, err := r.CountExecutionsFiltered(ctx, page, 3); err != nil || n != 3 {
		t.Fatalf("capped count = %d, %v; want 3", n, err)
	}

	// Scoped reads must never widen to org-wide on an empty scope id.
	if got, err := r.ListExecutionsByRunnerID(ctx, "", page); err != nil || len(got) != 0 {
		t.Fatalf("empty runner scope returned %d rows, err %v", len(got), err)
	}
	if got, err := r.ListExecutionsByTaskID(ctx, "", page); err != nil || len(got) != 0 {
		t.Fatalf("empty task scope returned %d rows, err %v", len(got), err)
	}
}

// RunTasks resolves live runs only; RunnerIDs lists every runner.
func TestRunTasksAndRunnerIDs(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	seedScoped(t, r, "e1", "t1", "r1", "ok", 1000)
	seedScoped(t, r, "e2", "t2", "r2", "ok", 2000)
	dbtest.InsertExecution(t, r.db, map[string]any{"id": "e3", "deleted_at": int64(5)})

	got, err := r.RunTasks(ctx, []string{"e1", "e2", "e3", "nope"})
	if err != nil {
		t.Fatal(err)
	}
	at := func(ms int64) *time.Time { return nullableEpochMS(&ms) }
	want := map[string]domain.RunTask{
		"e1": {TaskID: "t1", TaskName: "t1", RunnerID: "r1", TaskCounter: 1, StartedAt: at(1000)},
		"e2": {TaskID: "t2", TaskName: "t2", RunnerID: "r2", TaskCounter: 1, StartedAt: at(2000)},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("RunTasks = %+v, want %+v", got, want)
	}
	ids, err := r.RunnerIDs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, ids, []string{"r1", "r2"})
}
