package orgrepo

import (
	"context"
	"database/sql"
	"strings"

	"github.com/runwisp/station-backend/internal/platform/ptr"

	orgsqlc "github.com/runwisp/station-backend/internal/db/org/sqlc"
	"github.com/runwisp/station-backend/internal/domain"
)

// runDurationKey is a run's duration for the duration order, matching the
// expression the idx_executions_*_duration indexes are built on: an
// unfinished run has none yet and sorts as -1, the shortest.
const runDurationKey = "COALESCE(finished_at - started_at, -1)"

// runTime is when a run happened, for the date filter: its start, or for one
// that never started (skipped, still queued) when it was created.
const runTime = "COALESCE(started_at, created_at)"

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
		conds = append(conds, "task_id IN ("+addAll(p, f.TaskIDs)+")")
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
		conds = append(conds, runTime+" >= "+p.add(f.FromMS))
	}
	if f.ToMS != 0 {
		conds = append(conds, runTime+" <= "+p.add(f.ToMS))
	}
	return strings.Join(conds, " AND ")
}

// scopeCond matches rows of the scope's tasks or runners; taskCol is the
// column holding the task id. A grant list is short, so one bound parameter
// per ID is fine.
func scopeCond(p *params, s *domain.TaskScope, taskCol string) string {
	var ors []string
	if len(s.TaskIDs) > 0 {
		ors = append(ors, taskCol+" IN ("+addAll(p, s.TaskIDs)+")")
	}
	if len(s.RunnerIDs) > 0 {
		ors = append(ors, "runner_id IN ("+addAll(p, s.RunnerIDs)+")")
	}
	if len(ors) == 0 {
		return "FALSE"
	}
	return "(" + strings.Join(ors, " OR ") + ")"
}

// ListExecutions reads one page of the org's runs across all runners and
// tasks; f.RunnerID / f.TaskID optionally narrow it. The zero-value filter
// (plus a Limit) yields the newest-first live rows. It is hand-built (not
// sqlc) because the order and the keyset bound differ per sort; only fixed
// fragments are interpolated, every value is bound.
//
// The created order seeks the primary key, idx_executions_task or
// idx_executions_runner; the duration order the matching
// idx_executions_*_duration. Either way a later page starts at its cursor,
// not at the org's newest run.
func (r *Repo) ListExecutions(ctx context.Context, f domain.ExecutionListFilter) ([]domain.Execution, error) {
	query, args := runPageQuery(r.orgID, f)
	return queryRows(ctx, r, query, args, func(rows *sql.Rows) (domain.Execution, error) {
		row, taskName, taskDisplayName, err := scanExecutionRow(rows)
		if err != nil {
			return domain.Execution{}, err
		}
		e, err := toDomainExecution(row)
		e.TaskName, e.TaskDisplayName = taskName, taskDisplayName
		return e, err
	})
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
		where += " AND (" + strings.Join(keys, ", ") + ") " + cmp + " (" + addAll(&p, vals) + ")"
	}
	// The task's name and display name ride along per returned row (primary-key
	// lookups, run only for the rows the limit lets through), so a list can
	// label its runs. They are two subqueries rather than a join so the
	// unqualified columns in where and order stay unambiguous.
	return "SELECT executions.*, (SELECT t.name FROM tasks AS t WHERE t.org_id = executions.org_id AND t.id = executions.task_id)" +
		", (SELECT task_display_name(t.org_id, t.runner_id, t.id, t.name, t.compose_service) FROM tasks AS t WHERE t.org_id = executions.org_id AND t.id = executions.task_id)" +
		" FROM executions WHERE " + where + " ORDER BY " + strings.Join(keys, dir+", ") + dir +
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
		&i.AlertAt,
		&i.MemoryKibSeconds,
		&name,
		&displayName,
	)
	return i, ptr.Deref(name), ptr.Deref(displayName), err
}
