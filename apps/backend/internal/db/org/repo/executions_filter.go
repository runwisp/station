package orgrepo

import (
	"context"
	"database/sql"
	"strconv"
	"strings"

	"github.com/runwisp/station-backend/internal/platform/ptr"

	orgsqlc "github.com/runwisp/station-backend/internal/db/org/sqlc"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/pgdb"
)

// runDurationKey is a run's duration for the duration order, matching the
// expression the idx_executions_*_duration indexes are built on: an
// unfinished run has none yet and sorts as -1, the shortest.
const runDurationKey = "COALESCE(finished_at - started_at, -1)"

// ListExecutions returns a filtered, sorted page of the org's executions across
// all runners and tasks; f.RunnerID / f.TaskID optionally narrow it. The
// zero-value filter (plus a Limit) yields the newest-first live rows.
func (r *Repo) ListExecutions(ctx context.Context, f domain.ExecutionListFilter) ([]domain.Execution, error) {
	return r.listExecutionsFiltered(ctx, f)
}

// CountExecutionsFiltered counts the rows ListExecutions would match (no
// order/offset), stopping at limit so the read touches at most limit rows. It
// backs every execution list endpoint's total (org-, task- and runner-scoped:
// f.TaskID / f.RunnerID narrow it via executionWhere).
func (r *Repo) CountExecutionsFiltered(ctx context.Context, f domain.ExecutionListFilter, limit int) (int, error) {
	var p params
	where := executionWhere(&p, r.orgID, f)
	var n int
	err := r.rawDB().QueryRowContext(ctx,
		"SELECT COUNT(*) FROM (SELECT 1 FROM executions WHERE "+where+" LIMIT "+p.add(int64(limit))+") AS matched",
		p.args...).Scan(&n)
	return n, err
}

// rawDB is the same counting wrapper the sqlc queries get (see repo.New);
// keeps runwisp_db_queries_total accurate for the raw reads here.
func (r *Repo) rawDB() pgdb.CoreDBTX {
	return pgdb.Counting(r.db, pgdb.DBKindOrg, r.orgID, r.reg)
}

// params collects bound arguments and hands out their $N placeholders.
type params struct{ args []any }

func (p *params) add(v any) string {
	p.args = append(p.args, v)
	return "$" + strconv.Itoa(len(p.args))
}

// executionWhere builds the WHERE clause (without the keyword) shared by the
// filtered list and count: the org, then a predicate only for each filter
// that is set. Only fixed fragments are concatenated; every value is a bound
// parameter.
func executionWhere(p *params, orgID string, f domain.ExecutionListFilter) string {
	conds := []string{"org_id = " + p.add(orgID)}
	if f.RunnerID != "" {
		conds = append(conds, "runner_id = "+p.add(f.RunnerID))
	}
	if f.TaskID != "" {
		conds = append(conds, "task_id = "+p.add(f.TaskID))
	}
	if len(f.TaskIDs) > 0 {
		// ponytail: IN sorts these tasks' runs together; switch to a top-N
		// LATERAL merge per task if retention is off and histories grow.
		ph := make([]string, len(f.TaskIDs))
		for i, id := range f.TaskIDs {
			ph[i] = p.add(id)
		}
		conds = append(conds, "task_id IN ("+strings.Join(ph, ", ")+")")
	}
	if f.Scope != nil {
		conds = append(conds, scopeCond(p, f.Scope, "task_id"))
	}
	if f.DeletedOnly {
		conds = append(conds, "deleted_at IS NOT NULL")
	} else {
		conds = append(conds, "deleted_at IS NULL")
	}
	if f.Status != "" {
		conds = append(conds, "status = "+p.add(f.Status))
	}
	if f.Trigger != "" {
		conds = append(conds, "triggered_by = "+p.add(string(f.Trigger)))
	}
	if f.ExitCode != nil {
		conds = append(conds, "exit_code = "+p.add(int64(*f.ExitCode)))
	}
	if f.FromMS != 0 {
		conds = append(conds, "started_at >= "+p.add(f.FromMS))
	}
	if f.ToMS != 0 {
		conds = append(conds, "started_at <= "+p.add(f.ToMS))
	}
	return strings.Join(conds, " AND ")
}

// scopeCond matches rows of the scope's tasks or runners; taskCol is the
// column holding the task id. A grant list is short, so one bound parameter
// per ID is fine.
func scopeCond(p *params, s *domain.TaskScope, taskCol string) string {
	var ors []string
	for _, c := range []struct {
		col string
		ids []string
	}{{taskCol, s.TaskIDs}, {"runner_id", s.RunnerIDs}} {
		col, ids := c.col, c.ids
		if len(ids) == 0 {
			continue
		}
		ph := make([]string, len(ids))
		for i, id := range ids {
			ph[i] = p.add(id)
		}
		ors = append(ors, col+" IN ("+strings.Join(ph, ", ")+")")
	}
	if len(ors) == 0 {
		return "FALSE"
	}
	return "(" + strings.Join(ors, " OR ") + ")"
}

// listExecutionsFiltered reads one page of the runs f matches, shared by
// the org-, task- and runner-scoped lists. It is hand-built (not sqlc)
// because the order and the keyset bound differ per sort; only fixed
// fragments are interpolated, every value is bound.
//
// The created order seeks the primary key, idx_executions_task or
// idx_executions_runner; the duration order the matching
// idx_executions_*_duration. Either way a later page starts at its cursor,
// not at the org's newest run.
func (r *Repo) listExecutionsFiltered(ctx context.Context, f domain.ExecutionListFilter) ([]domain.Execution, error) {
	query, args := runPageQuery(r.orgID, f)
	rows, err := r.rawDB().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]domain.Execution, 0, f.Limit)
	for rows.Next() {
		row, taskName, taskDisplayName, err := scanExecutionRow(rows)
		if err != nil {
			return nil, err
		}
		e, err := toDomainExecution(row)
		if err != nil {
			return nil, err
		}
		e.TaskName = taskName
		e.TaskDisplayName = taskDisplayName
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func runPageQuery(orgID string, f domain.ExecutionListFilter) (string, []any) {
	var p params
	where := executionWhere(&p, orgID, f)
	keys, vals := []string{"id"}, []any{}
	if f.After != nil {
		vals = []any{f.After.ID}
	}
	if f.Sort == domain.RunSortDuration {
		keys = []string{runDurationKey, "id"}
		if f.After != nil {
			vals = []any{f.After.DurationMs, f.After.ID}
		}
	}
	dir, cmp := " DESC", "<"
	if f.Asc {
		dir, cmp = " ASC", ">"
	}
	if f.After != nil {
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
	// The task's name and display name ride along per returned row (primary-key
	// lookups, run only for the rows the limit lets through), so a list can
	// label its runs. They are two subqueries rather than a join so the
	// unqualified columns in where and order stay unambiguous.
	return "SELECT executions.*, (SELECT t.name FROM tasks AS t WHERE t.org_id = executions.org_id AND t.id = executions.task_id)" +
		", (SELECT task_display_name(t.org_id, t.runner_id, t.id, t.name, t.compose_service) FROM tasks AS t WHERE t.org_id = executions.org_id AND t.id = executions.task_id)" +
		" FROM executions WHERE " + where + " ORDER BY " + strings.Join(order, ", ") +
		" LIMIT " + p.add(int64(f.Limit)), p.args
}

// scanExecutionRow scans one runPageQuery row (every executions column, then
// the task's name and display name) into the sqlc model.
// The field order MUST match internal/db/schema/org executions (mirrored by
// orgsqlc.Execution in models.go and the generated sqlc executions scans);
// a column added by a migration + sqlc regen requires adding it here too. The
// executions-filter DB test catches any drift.
func scanExecutionRow(rows *sql.Rows) (i orgsqlc.Execution, taskName, taskDisplayName string, err error) {
	var name, displayName *string
	err = rows.Scan(
		&i.OrgID,
		&i.ID,
		&i.TaskID,
		&i.ScheduleID,
		&i.RunnerID,
		&i.RunnerConnectionID,
		&i.RunnerConnectionFingerprint,
		&i.Status,
		&i.StartedAt,
		&i.FinishedAt,
		&i.ExitCode,
		&i.EndReason,
		&i.LogPath,
		&i.LogSize,
		&i.Script,
		&i.InputValues,
		&i.RetryOfExecutionID,
		&i.RetryAttempt,
		&i.DispatchAfter,
		&i.Priority,
		&i.TriggeredBy,
		&i.TriggeredByExecutionID,
		&i.IdempotencyKey,
		&i.UpdatedAt,
		&i.DispatchAttempts,
		&i.ExpectedTerminalBy,
		&i.TaskCounter,
		&i.DaemonAckedAt,
		&i.AckDeadline,
		&i.AckAttempts,
		&i.CreatedAt,
		&i.DeletedAt,
		&i.IsFailure,
		&i.PeakMemoryBytes,
		&i.CpuTimeMs,
		&i.QueuedAt,
		&i.TriggeredByUserID,
		&i.StoppedByUserID,
		&i.ServiceInstance,
		&i.Signal,
		&i.LogFirstLine,
		&name,
		&displayName,
	)
	return i, ptr.Deref(name), ptr.Deref(displayName), err
}
