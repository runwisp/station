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
		more := len(page) > size
		if more {
			page = page[:size]
		}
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

// Every sort walks every task once, in order, page after page; the list
// leaves script and env out; filters and the count agree.
func TestListTaskPageWalksEveryOrder(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	seedTaskPages(t, r)

	groupKey := func(t domain.Task) string {
		u := "0"
		if t.Group == "" {
			u = "1"
		}
		return u + "\x00" + t.Group + "\x00" + t.Name + "\x00" + t.ID
	}
	nameKey := func(t domain.Task) string { return t.Name + "\x00" + t.ID }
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
			if c.desc {
				a, b = b, a
			}
			return strings.Compare(c.key(a), c.key(b))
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

// A later page seeks its index past the cursor: no sort, no scan from the
// org's first task.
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
			After: &domain.TaskListKey{Group: "g1", Name: "task-050", ID: "T0050"}}
		query, args := taskPageQuery(dbtest.OrgID, f)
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
		text := strings.Join(plan, "\n")
		if !strings.Contains(text, c.index) || strings.Contains(text, "Sort") || !strings.Contains(text, "Index Cond") {
			t.Errorf("%s desc=%v plan:\n%s", c.sort, c.desc, text)
		}
	}
}

