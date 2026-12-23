package orgrepo

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/runwisp/station-backend/internal/db/dbtest"
	"github.com/runwisp/station-backend/internal/domain"
)

// seedTaskPages writes 250 tasks over runners r1 and r2: names repeat across
// runners (so ids break ties), a third have no group.
func seedTaskPages(t *testing.T, r *Repo) {
	t.Helper()
	// EnsureTask brings the runners; its tasks are replaced below.
	dbtest.EnsureTask(t, r.db, "seed", "r1")
	dbtest.EnsureTask(t, r.db, "seed2", "r2")
	if _, err := r.db.ExecContext(context.Background(), `DELETE FROM tasks WHERE org_id = $1`, dbtest.OrgID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.db.ExecContext(context.Background(), `
INSERT INTO tasks (org_id, id, runner_id, name, task_group, script, env, updated_at)
SELECT $1, 'T' || lpad(i::text, 4, '0'), CASE WHEN i % 2 = 0 THEN 'r1' ELSE 'r2' END,
       'task-' || lpad((i % 125)::text, 3, '0'),
       CASE WHEN i % 3 = 0 THEN NULL ELSE 'g' || (i % 4) END,
       '"echo hi"', '{"K":"v"}', 0
FROM generate_series(1, 250) AS i`, dbtest.OrgID); err != nil {
		t.Fatal(err)
	}
}

func walkTaskPages(t *testing.T, r *Repo, f domain.TaskListFilter, size int) []domain.Task {
	t.Helper()
	var all []domain.Task
	for {
		f.Limit = size + 1
		page, err := r.ListTaskPage(context.Background(), f)
		if err != nil {
			t.Fatal(err)
		}
		page, more := domain.TrimTaskPage(page, f.Sort, size)
		all = append(all, page...)
		if !more {
			return all
		}
		k := page[len(page)-1].ListKey()
		f.After = &k
		if len(all) > 1000 {
			t.Fatal("paging does not end")
		}
	}
}

// Every sort walks every copy once, in order (a task's copies by runner),
// page after page; the list leaves script and env out; filters and the count
// agree.
func TestListTaskPageWalksEveryOrder(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	seedTaskPages(t, r)

	groupKey := func(t domain.Task) string {
		u := "0"
		if t.Group == "" {
			u = "1"
		}
		return u + "\x00" + t.Group + "\x00" + t.Name
	}
	nameKey := func(t domain.Task) string { return t.Name }
	for _, c := range []struct {
		sort string
		desc bool
		key  func(domain.Task) string
	}{
		{domain.TaskSortGroup, false, groupKey},
		{domain.TaskSortGroup, true, groupKey},
		{domain.TaskSortName, false, nameKey},
		{domain.TaskSortName, true, nameKey},
	} {
		got := walkTaskPages(t, r, domain.TaskListFilter{Sort: c.sort, Desc: c.desc}, 37)
		if len(got) != 250 {
			t.Fatalf("%s desc=%v walked %d tasks, want 250", c.sort, c.desc, len(got))
		}
		ok := slices.IsSortedFunc(got, func(a, b domain.Task) int {
			n := strings.Compare(c.key(a), c.key(b))
			if c.desc {
				n = -n
			}
			if n == 0 {
				return strings.Compare(a.RunnerID, b.RunnerID)
			}
			return n
		})
		if !ok {
			t.Errorf("%s desc=%v is out of order", c.sort, c.desc)
		}
		seen := map[string]bool{}
		for _, task := range got {
			if seen[task.ID] {
				t.Fatalf("%s desc=%v lists %s twice", c.sort, c.desc, task.ID)
			}
			seen[task.ID] = true
			if task.Script != nil || task.Env != nil {
				t.Fatalf("%s listed with its script or env", task.ID)
			}
		}
	}

	f := domain.TaskListFilter{RunnerID: "r1", Group: "g2", Q: "TASK-01"}
	got := walkTaskPages(t, r, f, 5)
	for _, task := range got {
		if task.RunnerID != "r1" || task.Group != "g2" || !strings.HasPrefix(task.Name, "task-01") {
			t.Fatalf("filter let %+v through", task)
		}
	}
	if n, err := r.CountTaskPage(ctx, f, 1000); err != nil || n != len(got) || n == 0 {
		t.Fatalf("CountTaskPage = %d (err %v), walked %d", n, err, len(got))
	}
	scoped := walkTaskPages(t, r, domain.TaskListFilter{Scope: &domain.TaskScope{TaskIDs: []string{"T0003"}, RunnerIDs: []string{"r1"}}}, 50)
	if len(scoped) != 126 {
		t.Fatalf("scope listed %d tasks, want r1's 125 and T0003", len(scoped))
	}
	if n, err := r.CountTaskPage(ctx, domain.TaskListFilter{}, 100); err != nil || n != 100 {
		t.Fatalf("capped count = %d (err %v), want 100", n, err)
	}
	if got := walkTaskPages(t, r, domain.TaskListFilter{Deleted: true}, 50); len(got) != 0 {
		t.Fatalf("the trash lists %d live tasks", len(got))
	}
}

// A later page's keys seek their index past the cursor: no sort, no scan from
// the org's first task.
func TestListTaskPageSeeksItsIndex(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	seedTaskPages(t, r)
	conn, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Rollback() //nolint:errcheck
	// The table is small enough that a scan would win on cost; take that
	// choice away so the plan shows whether the index serves the order.
	if _, err := conn.ExecContext(ctx, "SET LOCAL enable_seqscan = off; SET LOCAL enable_sort = off"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		sort, index string
		desc        bool
	}{
		{domain.TaskSortGroup, "idx_tasks_list_group", false},
		{domain.TaskSortName, "idx_tasks_list_name", false},
		{domain.TaskSortName, "idx_tasks_list_name", true},
	} {
		f := domain.TaskListFilter{Sort: c.sort, Desc: c.desc, Limit: 20,
			After: &domain.TaskListKey{Group: "g1", Name: "task-050"}}
		var p params
		query := taskKeyQuery(&p, taskPageWhere(&p, dbtest.OrgID, f), f)
		rows, err := conn.QueryContext(ctx, "EXPLAIN "+query, p.args...)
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
		if !strings.Contains(text, c.index) || strings.Contains(text, "Sort") || !strings.Contains(text, "Index Cond") {
			t.Errorf("%s desc=%v plan:\n%s", c.sort, c.desc, text)
		}
	}
}

// A page holds every copy of the names it lists: by name, each page of 10
// tasks is their 20 copies on r1 and r2, and the count counts names.
func TestListTaskPageKeepsCopiesTogether(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	seedTaskPages(t, r)
	f := domain.TaskListFilter{Sort: domain.TaskSortName, Limit: 11}
	pages := 0
	for {
		rows, err := r.ListTaskPage(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		page, more := domain.TrimTaskPage(rows, f.Sort, 10)
		pages++
		if more && len(page) != 20 {
			t.Fatalf("page %d holds %d copies, want 20", pages, len(page))
		}
		for i := 0; i < len(page); i += 2 {
			if page[i].Name != page[i+1].Name || page[i].RunnerID != "r1" || page[i+1].RunnerID != "r2" {
				t.Fatalf("page %d splits %s from its copy", pages, page[i].Name)
			}
		}
		if !more {
			break
		}
		k := page[len(page)-1].ListKey()
		f.After = &k
	}
	if pages != 13 {
		t.Fatalf("walked %d pages, want 13 for 125 names", pages)
	}
	if n, err := r.CountTaskPage(ctx, domain.TaskListFilter{Sort: domain.TaskSortName}, 1000); err != nil || n != 125 {
		t.Fatalf("CountTaskPage = %d (err %v), want 125 names", n, err)
	}
}

// Upcoming fires come soonest first, skip disabled schedules and tasks, and
// keep to the caller's task scope.
func TestListUpcoming(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	for _, tk := range []struct{ id, runner string }{{"t1", "r1"}, {"t2", "r1"}, {"t3", "r2"}, {"t4", "r2"}} {
		dbtest.EnsureTask(t, r.db, tk.id, tk.runner)
	}
	if _, err := r.db.ExecContext(ctx, `
INSERT INTO schedules (org_id, id, task_id, cron, timezone, enabled, next_run_at, updated_at) VALUES
  ($1, 'sch1', 't1', '* * * * *', 'UTC', 1, 300, 0),
  ($1, 'sch2', 't2', '* * * * *', 'UTC', 1, 100, 0),
  ($1, 'sch3', 't3', '* * * * *', 'UTC', 1, 200, 0),
  ($1, 'sch4', 't3', '* * * * *', 'UTC', 0, 50, 0),
  ($1, 'sch5', 't4', '* * * * *', 'UTC', 1, 10, 0)`, dbtest.OrgID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.db.ExecContext(ctx, `UPDATE tasks SET enabled = 0 WHERE org_id = $1 AND id = 't4'`, dbtest.OrgID); err != nil {
		t.Fatal(err)
	}
	ids := func(scope *domain.TaskScope, limit int) []string {
		t.Helper()
		got, err := r.ListUpcoming(ctx, scope, limit)
		if err != nil {
			t.Fatal(err)
		}
		out := make([]string, len(got))
		for i, u := range got {
			out[i] = u.TaskID
		}
		return out
	}
	eq(t, ids(nil, 10), []string{"t2", "t3", "t1"})
	eq(t, ids(nil, 2), []string{"t2", "t3"})
	eq(t, ids(&domain.TaskScope{RunnerIDs: []string{"r2"}}, 10), []string{"t3"})
	eq(t, ids(&domain.TaskScope{TaskIDs: []string{"t1"}}, 10), []string{"t1"})
	eq(t, ids(&domain.TaskScope{}, 10), []string{})
}

// The failing order lists a runner's tasks whose newest run failed first,
// then the rest, each by name, across pages; a failure an ok run followed
// doesn't count.
func TestListTaskPageFailingFirst(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	seedTaskPages(t, r)
	for _, e := range []struct{ id, task, status string }{
		{"E01", "T0010", "err"},
		{"E02", "T0020", "ok"},
		{"E03", "T0020", "crashed"},
		{"E04", "T0030", "timeout"},
		{"E05", "T0030", "ok"},
		{"E06", "T0201", "err"}, // r2's: outside the runner
	} {
		runner := "r1"
		if e.task == "T0201" {
			runner = "r2"
		}
		dbtest.InsertExecution(t, r.db, map[string]any{"id": e.id, "task_id": e.task, "runner_id": runner, "status": e.status})
	}

	f := domain.TaskListFilter{Sort: domain.TaskSortFailing, RunnerID: "r1"}
	var got []domain.Task
	for len(got) < 1000 {
		f.Limit = 4
		page, err := r.ListTaskPage(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		page, more := domain.TrimTaskPage(page, f.Sort, 3)
		got = append(got, page...)
		if !more {
			break
		}
		last := page[len(page)-1]
		lr, err := r.LatestExecByTask(ctx, []string{last.ID})
		if err != nil {
			t.Fatal(err)
		}
		k := last.ListKey()
		k.Failing = lr[last.ID].Status.Failed()
		f.After = &k
	}
	if len(got) != 125 {
		t.Fatalf("walked %d tasks, want r1's 125", len(got))
	}
	if got[0].ID != "T0010" || got[1].ID != "T0020" {
		t.Fatalf("first = %s, %s; want the failing T0010, T0020", got[0].ID, got[1].ID)
	}
	rest := got[2:]
	if !slices.IsSortedFunc(rest, func(a, b domain.Task) int {
		return strings.Compare(a.Name+"\x00"+a.ID, b.Name+"\x00"+b.ID)
	}) {
		t.Error("the rest are not in name order")
	}
}

// The list carries the description, which the task list shows under the name.
func TestListTaskPageHasDescription(t *testing.T) {
	r := openOrgSchemaRepo(t)
	dbtest.EnsureTask(t, r.db, "T1", "r1")
	if _, err := r.db.ExecContext(context.Background(),
		`UPDATE tasks SET description = 'nightly backup' WHERE org_id = $1 AND id = 'T1'`, dbtest.OrgID); err != nil {
		t.Fatal(err)
	}
	page, err := r.ListTaskPage(context.Background(), domain.TaskListFilter{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(page) != 1 || page[0].Description != "nightly backup" {
		t.Fatalf("page = %+v, want T1 described as nightly backup", page)
	}
}

// The status filter keeps the failing tasks, the disabled ones or the
// services stopped by hand.
func TestListTaskPageStatus(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	seedTaskPages(t, r)
	if _, err := r.db.ExecContext(ctx, `
UPDATE tasks SET enabled = CASE WHEN id IN ('T0001', 'T0002') THEN 0 ELSE 1 END,
       kind = CASE WHEN id IN ('T0003', 'T0004') THEN 'service' ELSE kind END,
       desired_state = CASE id WHEN 'T0003' THEN 'stopped' WHEN 'T0004' THEN 'running' END
WHERE org_id = $1`, dbtest.OrgID); err != nil {
		t.Fatal(err)
	}
	for _, e := range []struct{ id, task, status string }{
		{"E01", "T0010", "err"},
		{"E02", "T0020", "crashed"},
		{"E03", "T0020", "ok"},
	} {
		dbtest.InsertExecution(t, r.db, map[string]any{"id": e.id, "task_id": e.task, "runner_id": "r1", "status": e.status})
	}
	ids := func(status string) []string {
		t.Helper()
		out := []string{}
		for _, task := range walkTaskPages(t, r, domain.TaskListFilter{Sort: domain.TaskSortName, Status: status}, 50) {
			out = append(out, task.ID)
		}
		slices.Sort(out)
		return out
	}
	eq(t, ids(domain.TaskStatusFailing), []string{"T0010"})
	eq(t, ids(domain.TaskStatusDisabled), []string{"T0001", "T0002"})
	eq(t, ids(domain.TaskStatusStopped), []string{"T0003"})

	services := walkTaskPages(t, r, domain.TaskListFilter{Kind: domain.KindService}, 50)
	if len(services) != 2 || !services[0].Kind.IsService() || !services[1].Kind.IsService() {
		t.Fatalf("kind=service listed %d tasks, want T0003 and T0004", len(services))
	}
	all := walkTaskPages(t, r, domain.TaskListFilter{}, 50)
	if tasks := walkTaskPages(t, r, domain.TaskListFilter{Kind: domain.KindTask}, 50); len(tasks) != len(all)-2 {
		t.Fatalf("kind=task listed %d of %d, want all but the 2 services", len(tasks), len(all))
	}
}
