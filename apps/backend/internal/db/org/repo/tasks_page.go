package orgrepo

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/runwisp/station-backend/internal/platform/ptr"

	orgsqlc "github.com/runwisp/station-backend/internal/db/org/sqlc"
	"github.com/runwisp/station-backend/internal/domain"
)

// taskPageColumns is all the task list shows; scripts, env and the TOML
// snapshot stay behind, they hold up to hundreds of KB a task.
const taskPageColumns = `id, runner_id, name, task_display_name(org_id, runner_id, id, name, compose_service), task_group, description, kind, distribution, sync, enabled, deleted_at, desired_state, updated_at, manual_trigger, input_definition, input_values`

// ListTaskPage reads one page of the task list: every copy f matches of the
// first f.Limit tasks after f.After, a task being one list key (a name, or a
// group and name). Like the run list it is hand-built rather than sqlc: the
// order and the keyset bound differ per sort, and a bound left out of the text
// (first page) is cheaper to plan than one switched off by an argument. Only
// fixed fragments are interpolated.
//
// The keys come from idx_tasks_list_group and idx_tasks_list_name, so a page
// costs a seek past the cursor plus the rows it filters out; the copies are
// then read by key.
// ponytail: a page reads every copy of its names, bounded by the org's task cap.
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
	keys := strings.Join(taskSortKeys(f.Sort), ", ")
	order := taskPageOrder(f)
	return "SELECT " + taskPageColumns + " FROM tasks WHERE " + where +
		" AND (" + keys + ") IN (" + taskKeyQuery(&p, where, f) + ")" +
		" ORDER BY " + order + ", runner_id", p.args
}

// taskKeyQuery selects the page's list keys: the first f.Limit after f.After.
func taskKeyQuery(p *params, where string, f domain.TaskListFilter) string {
	keys := taskSortKeys(f.Sort)
	cmp := ">"
	if f.Desc {
		cmp = "<"
	}
	if a := f.After; a != nil {
		var vals []any
		switch f.Sort {
		case domain.TaskSortName:
			vals = []any{a.Name}
		case domain.TaskSortFailing:
			vals = []any{!a.Failing, a.Name}
		default:
			vals = []any{a.Ungrouped, a.Group, a.Name}
		}
		ph := make([]string, len(vals))
		for i, v := range vals {
			ph[i] = p.add(v)
		}
		where += " AND (" + strings.Join(keys, ", ") + ") " + cmp + " (" + strings.Join(ph, ", ") + ")"
	}
	return "SELECT DISTINCT " + strings.Join(keys, ", ") + " FROM tasks WHERE " + where +
		" ORDER BY " + taskPageOrder(f) + " LIMIT " + p.add(int64(f.Limit))
}

func taskPageOrder(f domain.TaskListFilter) string {
	dir := " ASC"
	if f.Desc {
		dir = " DESC"
	}
	keys := taskSortKeys(f.Sort)
	order := make([]string, len(keys))
	for i, k := range keys {
		order[i] = k + dir
	}
	return strings.Join(order, ", ")
}

// CountTaskPage counts the tasks (list keys) f matches, ignoring its cursor,
// up to limit.
func (r *Repo) CountTaskPage(ctx context.Context, f domain.TaskListFilter, limit int) (int, error) {
	var p params
	where := taskPageWhere(&p, r.orgID, f)
	var n int
	err := r.rawDB().QueryRowContext(ctx,
		"SELECT count(*) FROM (SELECT DISTINCT "+strings.Join(taskSortKeys(f.Sort), ", ")+
			" FROM tasks WHERE "+where+" LIMIT "+p.add(int64(limit))+") AS matched",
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

// taskSortKeys is the list key of each sort, in order, matching its index
// column for column (the failing order has none); an unknown sort is the
// group order. The copies of one task share a key.
func taskSortKeys(sort string) []string {
	switch sort {
	case domain.TaskSortName:
		return []string{"name"}
	case domain.TaskSortFailing:
		return []string{taskNotFailing, "name"}
	}
	return []string{"(task_group IS NULL)", "COALESCE(task_group, '')", "name"}
}

func taskPageWhere(p *params, orgID string, f domain.TaskListFilter) string {
	conds := []string{"org_id = " + p.add(orgID)}
	if f.Deleted {
		conds = append(conds, "deleted_at IS NOT NULL")
	} else {
		conds = append(conds, "deleted_at IS NULL")
	}
	if f.RunnerID != "" {
		conds = append(conds, "runner_id = "+p.add(f.RunnerID))
	}
	if f.Group != "" {
		conds = append(conds, "task_group = "+p.add(f.Group))
	}
	if f.Scope != nil {
		conds = append(conds, scopeCond(p, f.Scope, "id"))
	}
	switch f.Status {
	case domain.TaskStatusFailing:
		// ponytail: the same per-task seek as the failing order, so a sparse
		// match reads every task the other filters keep.
		conds = append(conds, "NOT "+taskNotFailing)
	case domain.TaskStatusDisabled:
		conds = append(conds, "enabled = 0")
	case domain.TaskStatusStopped:
		conds = append(conds, "kind = 'service' AND desired_state = 'stopped'")
	}
	if f.Q != "" {
		q := p.add(strings.ToLower(f.Q))
		conds = append(conds, "(strpos(lower(name), "+q+") > 0 OR strpos(lower(runner_id), "+q+") > 0"+
			" OR strpos(lower(COALESCE(task_group, '')), "+q+") > 0 OR strpos(lower(id), "+q+") > 0)")
	}
	return strings.Join(conds, " AND ")
}

func scanTaskPageRow(rows *sql.Rows) (domain.Task, error) {
	var (
		t                  domain.Task
		group, description *string
		kind, sync         *string
		desiredState       *string
		enabled, updatedAt int64
		manualTrigger      int64
		deletedAt          *int64
		distribution       string
		inputDef, inputs   *string
	)
	if err := rows.Scan(&t.ID, &t.RunnerID, &t.Name, &t.DisplayName, &group, &description, &kind, &distribution, &sync,
		&enabled, &deletedAt, &desiredState, &updatedAt, &manualTrigger, &inputDef, &inputs); err != nil {
		return domain.Task{}, err
	}
	// The list says whether Run now must ask for parameter values.
	if inputDef != nil && *inputDef != "" {
		if err := json.Unmarshal([]byte(*inputDef), &t.InputDefinition); err != nil {
			return domain.Task{}, fmt.Errorf("decode input_definition: %w", err)
		}
	}
	values, err := jsonStringToMap(inputs)
	if err != nil {
		return domain.Task{}, fmt.Errorf("decode input_values: %w", err)
	}
	t.InputValues = values
	t.Group = ptr.Deref(group)
	t.Description = ptr.Deref(description)
	// A NULL kind is a plain task, as in toDomainTask.
	t.Kind = domain.KindTask
	if kind != nil && *kind != "" {
		t.Kind = domain.TaskKind(*kind)
	}
	t.Distribution = domain.Distribution(distribution)
	t.Sync = sync
	t.Enabled = int64ToBool(enabled)
	t.DeletedAt = nullableEpochMS(deletedAt)
	t.DesiredState = domain.ServiceDesiredState(ptr.Deref(desiredState))
	t.UpdatedAt = epochMSToTime(updatedAt)
	t.NoManualTrigger = manualTrigger == 0
	return t, nil
}

// ListUpcoming reads the soonest scheduled fires of enabled tasks, walking
// idx_schedules_next_run_at; scope narrows them as it does the task list. A
// task with several schedules may appear once per schedule.
func (r *Repo) ListUpcoming(ctx context.Context, scope *domain.TaskScope, limit int) ([]domain.UpcomingRun, error) {
	var p params
	where := "s.org_id = " + p.add(r.orgID) +
		" AND s.next_run_at IS NOT NULL AND s.enabled = 1 AND t.enabled = 1 AND t.deleted_at IS NULL"
	if scope != nil {
		where += " AND " + scopeCond(&p, scope, "t.id")
	}
	rows, err := r.rawDB().QueryContext(ctx,
		"SELECT t.id, t.runner_id, t.name, task_display_name(t.org_id, t.runner_id, t.id, t.name, t.compose_service), s.next_run_at FROM schedules s"+
			" JOIN tasks t ON t.org_id = s.org_id AND t.id = s.task_id WHERE "+where+
			" ORDER BY s.next_run_at, s.id LIMIT "+p.add(int64(limit)), p.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.UpcomingRun, 0, limit)
	for rows.Next() {
		var u domain.UpcomingRun
		var at int64
		if err := rows.Scan(&u.TaskID, &u.RunnerID, &u.Name, &u.DisplayName, &at); err != nil {
			return nil, err
		}
		u.At = epochMSToTime(at)
		out = append(out, u)
	}
	return out, rows.Err()
}
