package orgsqlc

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/runwisp/station-backend/internal/db/dbtest"
)

// TestActiveConcurrencyByRunner_ZeroFillsDrainedLeak pins the fix for the
// concurrency-counter leak: the worker's Sync is lower-only and can only
// correct an in-memory counter for keys present in this query's
// result. A plain `GROUP BY runner_id` over executions silently omits a
// runner once its last active execution drains: exactly the moment a
// counter leaked by a crash (between the terminal UPDATE and the Release
// call) needs correcting. r1 has zero active executions and a
// concurrency_limit, so it must still appear with n=0.
func TestActiveConcurrencyByRunner_ZeroFillsDrainedLeak(t *testing.T) {
	db := openOrgSchemaDB(t)
	ctx := context.Background()
	q := New(db)

	mustExec(t, db, `INSERT INTO runners (org_id, id, concurrency_limit, updated_at) VALUES ('test-org', 'r1', 1, 0)`)
	// r2 enforces no limit and runs nothing, so it must be excluded from the
	// zero-fill (an unbounded result set otherwise).
	mustExec(t, db, `INSERT INTO runners (org_id, id, concurrency_limit, updated_at) VALUES ('test-org', 'r2', NULL, 0)`)

	rows, err := q.ActiveConcurrencyByRunner(ctx, dbtest.OrgID)
	if err != nil {
		t.Fatalf("ActiveConcurrencyByRunner: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("expected exactly 1 row (r1 zero-filled, r2 excluded), got %d: %+v", len(rows), rows)
	}
	if rows[0].RunnerID != "r1" || rows[0].N != 0 {
		t.Errorf("expected {r1, n=0}, got %+v", rows[0])
	}
}

// TestActiveConcurrencyByTask_CountsActiveAndZeroFillsIdle covers both
// branches in one org: t1 has one active (running) execution and one
// terminal (ok) execution, only the active one must count. t2 has zero
// executions at all and must still be zero-filled.
func TestActiveConcurrencyByTask_CountsActiveAndZeroFillsIdle(t *testing.T) {
	db := openOrgSchemaDB(t)
	ctx := context.Background()
	q := New(db)

	mustExec(t, db, `INSERT INTO runners (org_id, id, updated_at) VALUES ('test-org', 'r1', 0)`)
	mustExec(t, db, `INSERT INTO tasks (org_id, id, runner_id, name, concurrency_limit, updated_at) VALUES ('test-org', 't1', 'r1', 'task-one', 1, 0)`)
	mustExec(t, db, `INSERT INTO tasks (org_id, id, runner_id, name, concurrency_limit, updated_at) VALUES ('test-org', 't2', 'r1', 'task-two', 1, 0)`)
	mustExec(t, db, `INSERT INTO executions (org_id, id, task_id, runner_id, status, triggered_by, updated_at, task_counter) VALUES ('test-org', 'e1', 't1', 'r1', 'running', 'manual', 0, 1)`)
	mustExec(t, db, `INSERT INTO executions (org_id, id, task_id, runner_id, status, triggered_by, updated_at, task_counter) VALUES ('test-org', 'e2', 't1', 'r1', 'ok', 'manual', 0, 2)`)

	rows, err := q.ActiveConcurrencyByTask(ctx, dbtest.OrgID)
	if err != nil {
		t.Fatalf("ActiveConcurrencyByTask: %v", err)
	}
	got := map[string]int64{}
	for _, r := range rows {
		got[r.TaskID] = r.N
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 rows (t1 and zero-filled t2), got %+v", got)
	}
	if got["t1"] != 1 {
		t.Errorf("t1: expected n=1 (only the running row counts), got %d", got["t1"])
	}
	if got["t2"] != 0 {
		t.Errorf("t2: expected zero-filled n=0, got %d", got["t2"])
	}
}

// Plain join forms of the concurrency queries, scanning every run. The
// correlated COUNTs the real queries use must return exactly what these do.
const (
	joinActiveByRunner = `SELECT r.id, COALESCE(SUM(CASE WHEN e.status IN ('dispatched', 'running', 'stopping') THEN 1 ELSE 0 END), 0)::bigint
		FROM runners r LEFT JOIN executions e ON e.runner_id = r.id
		GROUP BY r.id, r.concurrency_limit
		HAVING r.concurrency_limit IS NOT NULL OR COUNT(*) FILTER (WHERE e.status IN ('dispatched', 'running', 'stopping')) > 0`
	joinActiveByTask = `SELECT t.id, COALESCE(SUM(CASE WHEN e.status IN ('dispatched', 'running', 'stopping') THEN 1 ELSE 0 END), 0)::bigint
		FROM tasks t LEFT JOIN executions e ON e.task_id = t.id
		GROUP BY t.id, t.concurrency_limit
		HAVING t.concurrency_limit IS NOT NULL OR COUNT(*) FILTER (WHERE e.status IN ('dispatched', 'running', 'stopping')) > 0`
)

// seedHistory stages runners and tasks with and without limits, plus
// executions in every status, so the equivalence test exercises zero-fill,
// the status filter and the runner/task scoping at once.
func seedHistory(t *testing.T, db *sql.DB) {
	t.Helper()
	mustExec(t, db, `INSERT INTO runners (org_id, id, concurrency_limit, updated_at) VALUES ('test-org', 'r1', 2, 0), ('test-org', 'r2', NULL, 0), ('test-org', 'r3', 1, 0)`)
	mustExec(t, db, `INSERT INTO tasks (org_id, id, runner_id, name, concurrency_limit, updated_at) VALUES
		('test-org', 't1', 'r1', 'a', 1, 0), ('test-org', 't2', 'r1', 'b', NULL, 0), ('test-org', 't3', 'r2', 'c', 3, 0), ('test-org', 't4', 'r2', 'd', 1, 0)`)
	statuses := []string{"pending", "dispatched", "running", "stopping", "ok", "err", "timeout", "crashed", "stopped", "skip"}
	for i, task := range []struct{ id, runner string }{{"t1", "r1"}, {"t2", "r1"}, {"t3", "r2"}} {
		for j, st := range statuses[i:] {
			dbtest.InsertExecution(t, db, map[string]any{
				"id": fmt.Sprintf("x%d%02d", i, j), "task_id": task.id, "runner_id": task.runner, "status": st, "triggered_by": "manual",
			})
		}
	}
}

func queryCounts(t *testing.T, db *sql.DB, query string) map[string]int64 {
	t.Helper()
	rows, err := db.QueryContext(context.Background(), query)
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var id string
		var n int64
		if err := rows.Scan(&id, &n); err != nil {
			t.Fatalf("scan: %v", err)
		}
		out[id] = n
	}
	return out
}

func TestActiveConcurrency_MatchesPlainJoin(t *testing.T) {
	db := openOrgSchemaDB(t)
	seedHistory(t, db)
	q := New(db)
	ctx := context.Background()

	runnerRows, err := q.ActiveConcurrencyByRunner(ctx, dbtest.OrgID)
	if err != nil {
		t.Fatalf("ActiveConcurrencyByRunner: %v", err)
	}
	gotRunners := map[string]int64{}
	for _, r := range runnerRows {
		gotRunners[r.RunnerID] = r.N
	}
	if want := queryCounts(t, db, joinActiveByRunner); !maps.Equal(gotRunners, want) {
		t.Errorf("by runner = %v, join = %v", gotRunners, want)
	}

	taskRows, err := q.ActiveConcurrencyByTask(ctx, dbtest.OrgID)
	if err != nil {
		t.Fatalf("ActiveConcurrencyByTask: %v", err)
	}
	gotTasks := map[string]int64{}
	for _, r := range taskRows {
		gotTasks[r.TaskID] = r.N
	}
	if want := queryCounts(t, db, joinActiveByTask); !maps.Equal(gotTasks, want) {
		t.Errorf("by task = %v, join = %v", gotTasks, want)
	}
}

// TestLatestExecutionByTask_SkipsSoftDeleted: a trashed newest row must fall
// back to the next newest; a task whose only run is trashed, and a task with
// no runs, are absent.
func TestLatestExecutionByTask_SkipsSoftDeleted(t *testing.T) {
	db := openOrgSchemaDB(t)
	mustExec(t, db, `INSERT INTO runners (org_id, id, updated_at) VALUES ('test-org', 'r1', 0)`)
	mustExec(t, db, `INSERT INTO tasks (org_id, id, runner_id, name, updated_at) VALUES ('test-org', 't1', 'r1', 'a', 0), ('test-org', 't2', 'r1', 'b', 0), ('test-org', 't3', 'r1', 'c', 0), ('test-org', 't4', 'r1', 'd', 0)`)
	mustExec(t, db, `INSERT INTO executions (org_id, id, task_id, runner_id, status, triggered_by, updated_at, deleted_at, task_counter) VALUES
		('test-org', 'a1', 't1', 'r1', 'ok', 'manual', 0, NULL, 1),
		('test-org', 'a2', 't1', 'r1', 'err', 'manual', 0, NULL, 2),
		('test-org', 'a3', 't1', 'r1', 'ok', 'manual', 0, 5, 3),
		('test-org', 'b1', 't2', 'r1', 'ok', 'manual', 0, 5, 1),
		('test-org', 'd1', 't4', 'r1', 'ok', 'manual', 0, NULL, 1),
		('test-org', 'd2', 't4', 'r1', 'running', 'manual', 0, NULL, 2)`)

	rows, err := New(db).LatestExecutionByTask(context.Background(), LatestExecutionByTaskParams{
		OrgID: dbtest.OrgID, IdsJson: `["t1","t2","t3","t4"]`,
	})
	if err != nil {
		t.Fatalf("LatestExecutionByTask: %v", err)
	}
	got := map[string]string{}
	for _, r := range rows {
		got[r.TaskID] = r.ID + "/" + r.Status
	}
	if want := map[string]string{"t1": "a2/err", "t4": "d2/running"}; !maps.Equal(got, want) {
		t.Errorf("latest = %v, want %v", got, want)
	}
}

func TestListActiveByConnection_OnlyLiveRowsOfConnection(t *testing.T) {
	db := openOrgSchemaDB(t)
	dbtest.EnsureTask(t, db, "t1", "r1")
	mustExec(t, db, `INSERT INTO executions (org_id, id, task_id, runner_id, runner_connection_id, status, triggered_by, updated_at, task_counter) VALUES
		('test-org', 'a1', 't1', 'r1', 'c1', 'running', 'manual', 0, 1),
		('test-org', 'a2', 't1', 'r1', 'c1', 'stopping', 'manual', 0, 2),
		('test-org', 'a3', 't1', 'r1', 'c1', 'dispatched', 'manual', 0, 3),
		('test-org', 'a4', 't1', 'r1', 'c1', 'ok', 'manual', 0, 4),
		('test-org', 'a5', 't1', 'r1', 'c2', 'running', 'manual', 0, 5)`)
	conn := "c1"
	rows, err := New(db).ListActiveByConnection(context.Background(), ListActiveByConnectionParams{
		OrgID: dbtest.OrgID, RunnerID: "r1", RunnerConnectionID: &conn, Limit: 10,
	})
	if err != nil {
		t.Fatalf("ListActiveByConnection: %v", err)
	}
	var ids []string
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	if want := []string{"a1", "a2", "a3"}; !slices.Equal(ids, want) {
		t.Errorf("ids = %v, want %v", ids, want)
	}
}

func mustExec(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.ExecContext(context.Background(), query, args...); err != nil {
		t.Fatalf("exec %q: %v", query, err)
	}
}
