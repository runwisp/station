package orgrepo

import (
	"context"
	"testing"

	"github.com/runwisp/station-backend/internal/db/dbtest"
	"github.com/runwisp/station-backend/internal/domain"
)

// A compose service shows by its compose name unless another live task on
// its runner has the same compose service or is named it; then every task in
// the clash shows its full name. The rule is read-time, so adding, trashing
// or reviving a task changes the others' display names at once.
func TestTaskDisplayName(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	dbtest.EnsureTask(t, r.db, "seed", "r1")
	dbtest.EnsureTask(t, r.db, "seed2", "r2")
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := r.db.ExecContext(ctx, q, append([]any{dbtest.OrgID}, args...)...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`DELETE FROM tasks WHERE org_id = $1`)
	insert := func(id, runner, name, svc string) {
		t.Helper()
		var s any
		if svc != "" {
			s = svc
		}
		exec(`INSERT INTO tasks (org_id, id, runner_id, name, compose_service, script, env, updated_at)
VALUES ($1, $2, $3, $4, $5, '"echo hi"', '{}', 0)`, id, runner, name, s)
	}
	insert("A", "r1", "orange.api", "api")
	insert("B", "r2", "orange.api", "api") // other runner: no clash
	insert("C", "r1", "orange.db", "db")
	insert("D", "r1", "other.db", "db") // same service on r1: both full
	insert("E", "r1", "orange.admin", "admin")
	insert("F", "r1", "backup", "") // plain task

	want := map[string]string{
		"A": "api", "B": "api", "C": "orange.db", "D": "other.db", "E": "admin", "F": "backup",
	}
	check := func(want map[string]string) {
		t.Helper()
		for id, w := range want {
			got, err := r.GetTaskByID(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if got.DisplayName != w {
				t.Errorf("GetTaskByID(%s).DisplayName = %q, want %q", id, got.DisplayName, w)
			}
		}
		page, err := r.ListTaskPage(ctx, domain.TaskListFilter{Limit: 100})
		if err != nil {
			t.Fatal(err)
		}
		for _, task := range page {
			if w, ok := want[task.ID]; ok && task.DisplayName != w {
				t.Errorf("ListTaskPage %s.DisplayName = %q, want %q", task.ID, task.DisplayName, w)
			}
		}
	}
	check(want)

	// A custom task named like a compose service takes the short name away.
	insert("G", "r1", "admin", "")
	want["E"], want["G"] = "orange.admin", "admin"
	check(want)

	// Trashing it, or one of a clashing pair, gives the short name back.
	exec(`UPDATE tasks SET deleted_at = 1 WHERE org_id = $1 AND id IN ('G', 'D')`)
	delete(want, "G")
	delete(want, "D")
	want["E"], want["C"] = "admin", "db"
	check(want)
}
