package orgrepo

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/runwisp/station-backend/internal/platform/ptr"

	orgsqlc "github.com/runwisp/station-backend/internal/db/org/sqlc"
	"github.com/runwisp/station-backend/internal/domain"
)

// taskPageColumns is all the task list shows; scripts, env and the TOML
// snapshot stay behind, they hold up to hundreds of KB a task.
const taskPageColumns = `id, runner_id, name, task_display_name(org_id, runner_id, id, name, compose_service), task_group, kind, distribution, sync, enabled, deleted_at, desired_state, updated_at`

// ListTaskPage reads one page of the task list. Like the run list it is
// hand-built rather than sqlc: the order and the keyset bound differ per
// sort, and a bound left out of the text (first page) is cheaper to plan than
// one switched off by an argument. Only fixed fragments are interpolated.
//
// The orders are served by idx_tasks_list_group and idx_tasks_list_name, so a
// page costs a seek past the cursor plus the rows it filters out.
func (r *Repo) ListTaskPage(ctx context.Context, f domain.TaskListFilter) ([]domain.Task, error) {
	query, args := taskPageQuery(r.orgID, f)
	rows, err := r.rawDB().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.Task, 0, f.Limit)
	for rows.Next() {
		t, err := scanTaskPageRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func taskPageQuery(orgID string, f domain.TaskListFilter) (string, []any) {
	var p params
	where := taskPageWhere(&p, orgID, f)
	keys := taskSortKeys(f.Sort)
	dir, cmp := " ASC", ">"
	if f.Desc {
		dir, cmp = " DESC", "<"
	}
	if a := f.After; a != nil {
		var vals []any
		switch f.Sort {
		case domain.TaskSortName:
			vals = []any{a.Name, a.ID}
		case domain.TaskSortFailing:
			vals = []any{!a.Failing, a.Name, a.ID}
		default:
			vals = []any{a.Ungrouped, a.Group, a.Name, a.ID}
		}
		ph := make([]string, len(vals))
		for i, v := range vals {
			ph[i] = p.add(v)
		}
		where += " AND (" + strings.Join(keys, ", ") + ") " + cmp + " (" + strings.Join(ph, ", ") + ")"
	}
	order := make([]string, len(keys))
	for i, k := range keys {
		order[i] = k + dir
	}
	return "SELECT " + taskPageColumns + " FROM tasks WHERE " + where +
		" ORDER BY " + strings.Join(order, ", ") + " LIMIT " + p.add(int64(f.Limit)), p.args
}

// CountTaskPage counts the tasks f matches, ignoring its cursor, up to limit.
func (r *Repo) CountTaskPage(ctx context.Context, f domain.TaskListFilter, limit int) (int, error) {
	var p params
	where := taskPageWhere(&p, r.orgID, f)
	var n int
	err := r.rawDB().QueryRowContext(ctx,
		"SELECT count(*) FROM (SELECT 1 FROM tasks WHERE "+where+" LIMIT "+p.add(int64(limit))+") AS matched",
		p.args...).Scan(&n)
	return n, err
}

// TaskRefsByID returns "runner/display name" of each of ids that exists, keyed by id.
func (r *Repo) TaskRefsByID(ctx context.Context, ids []string) (map[string]string, error) {
	out := make(map[string]string, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	idsJSON, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	rows, err := r.q.ListTaskRefsByIDs(ctx, orgsqlc.ListTaskRefsByIDsParams{OrgID: r.orgID, IdsJson: string(idsJSON)})
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.ID] = row.RunnerID + "/" + row.DisplayName
	}
	return out, nil
}

// taskNotFailing is false for a task whose newest run failed, so an ascending
// order lists those first. Its statuses are domain.ExecutionStatus.Failed's.
// ponytail: one backwards seek on idx_executions_task per task, then a sort,
// so a page reads every task the filter keeps; callers bound it to one runner.
const taskNotFailing = `COALESCE((SELECT e.status FROM executions e
	WHERE e.org_id = tasks.org_id AND e.task_id = tasks.id AND e.deleted_at IS NULL
	ORDER BY e.id DESC LIMIT 1) NOT IN ('err', 'timeout', 'crashed'), true)`

// taskSortKeys is the order of each sort, matching its index column for
// column (the failing order has none); an unknown sort is the group order.
func taskSortKeys(sort string) []string {
	switch sort {
	case domain.TaskSortName:
		return []string{"name", "id"}
	case domain.TaskSortFailing:
		return []string{taskNotFailing, "name", "id"}
	}
	return []string{"(task_group IS NULL)", "COALESCE(task_group, '')", "name", "id"}
}

