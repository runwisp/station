package orgrepo

import (
	"context"
	"strings"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
)

// The summary queries are hand-built like the run list, so a task or runner
// filter left out of the text lets the plan seek the matching index. Their
// outcome reads cover only the window: id >= since_id, where since_id is the
// smallest ULID of the window start (ids are ULIDs minted at enqueue time), a
// range on the primary key, idx_executions_task or idx_executions_runner. So
// the cost does not grow with kept history.

const (
	summaryFailed  = "status IN ('err', 'timeout', 'crashed')"
	summaryOKTimed = "status = 'ok' AND started_at IS NOT NULL AND finished_at IS NOT NULL"
)

// SummarizeExecutions returns the run-health rollup of the runs f keeps, its
// outcome counts limited to executions enqueued at or after since.
//
//   - pending counts every pending row through the idx_executions_pending_due
//     partial index (only live pending rows live there).
//   - active counts every in-flight row, one (runner_id, status) seek per runner
//     on idx_executions_runner_pending (status leads no index). Rows of a
//     deleted runner are gone with it (ON DELETE CASCADE).
//
// Pending and in-flight rows are never soft-deleted (only terminal rows are),
// so those two counts need no deleted_at filter. 'stopped'/'skip' rows count
// toward total but neither success nor failure.
func (r *Repo) SummarizeExecutions(ctx context.Context, since time.Time, f domain.ExecutionSummaryFilter) (domain.ExecutionSummary, error) {
	query, args := summaryQuery(r.orgID, ulidLowerBound(since), f)
	var (
		s                        domain.ExecutionSummary
		lastFailure, lastSuccess *int64
	)
	err := r.rawDB().QueryRowContext(ctx, query, args...).Scan(&s.Total, &s.Succeeded, &s.Failed, &s.Active, &s.Pending,
		&lastFailure, &lastSuccess, &s.AvgSuccessDurationMs, &s.MedianSuccessDurationMs)
	if err != nil {
		return domain.ExecutionSummary{}, err
	}
	s.LastFailureAt = nullableEpochMS(lastFailure)
	s.LastSuccessAt = nullableEpochMS(lastSuccess)
	return s, nil
}

// CountExecutionsByHour returns per-UTC-hour outcome counts of the runs f
// keeps that were enqueued at or after since, oldest first; hours without runs
// are absent. A run lands in the hour of its started_at, or of created_at
// while it has not started. "Other" is every row that is neither a success
// nor a failure (stopped, skip, pending, in-flight), so the three counts sum
// to the hour's total.
func (r *Repo) CountExecutionsByHour(ctx context.Context, since time.Time, f domain.ExecutionSummaryFilter) ([]domain.ExecutionHour, error) {
	var p params
	org := p.add(r.orgID)
	and := summaryNarrow(&p, f)
	rows, err := r.rawDB().QueryContext(ctx, `SELECT
    COALESCE(started_at, created_at) / 3600000 * 3600000,
    COUNT(*) FILTER (WHERE status = 'ok'),
    COUNT(*) FILTER (WHERE `+summaryFailed+`),
    COUNT(*) FILTER (WHERE status NOT IN ('ok', 'err', 'timeout', 'crashed'))
FROM executions
WHERE org_id = `+org+` AND id >= `+p.add(ulidLowerBound(since))+` AND deleted_at IS NULL`+and+`
GROUP BY 1 ORDER BY 1`, p.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.ExecutionHour
	for rows.Next() {
		var h domain.ExecutionHour
		var start int64
		if err := rows.Scan(&start, &h.Succeeded, &h.Failed, &h.Other); err != nil {
			return nil, err
		}
		h.Start = epochMSToTime(start)
		out = append(out, h)
	}
	return out, rows.Err()
}

// summaryNarrow is f's conditions as " AND ..." ("" for none). Unqualified
// columns resolve to the executions row of whichever (sub)query they sit in,
// so one set serves every part of the rollup.
func summaryNarrow(p *params, f domain.ExecutionSummaryFilter) string {
	var narrow []string
	if len(f.TaskIDs) > 0 {
		ph := make([]string, len(f.TaskIDs))
		for i, id := range f.TaskIDs {
			ph[i] = p.add(id)
		}
		narrow = append(narrow, "task_id IN ("+strings.Join(ph, ", ")+")")
	}
	if f.RunnerID != "" {
		narrow = append(narrow, "runner_id = "+p.add(f.RunnerID))
	}
	if f.Scope != nil {
		narrow = append(narrow, scopeCond(p, f.Scope, "task_id"))
	}
	if f.NoServices {
		narrow = append(narrow, "triggered_by <> "+p.add(string(domain.TriggerCodeService)))
	}
	if len(narrow) == 0 {
		return ""
	}
	return " AND " + strings.Join(narrow, " AND ")
}

func summaryQuery(orgID, sinceID string, f domain.ExecutionSummaryFilter) (string, []any) {
	var p params
	org := p.add(orgID)
	and := summaryNarrow(&p, f)
	return `SELECT
    COUNT(*),
    COUNT(*) FILTER (WHERE status = 'ok'),
    COUNT(*) FILTER (WHERE ` + summaryFailed + `),
    (SELECT COALESCE(SUM((
        SELECT COUNT(*) FROM executions
        WHERE org_id = r.org_id AND runner_id = r.id
          AND status IN ('dispatched', 'running', 'stopping')` + and + `
    )), 0)::bigint FROM runners r WHERE r.org_id = ` + org + `),
    (SELECT COUNT(*) FROM executions WHERE org_id = ` + org + ` AND status = 'pending'` + and + `),
    MAX(finished_at) FILTER (WHERE ` + summaryFailed + `),
    MAX(finished_at) FILTER (WHERE status = 'ok'),
    round(AVG(finished_at - started_at) FILTER (WHERE ` + summaryOKTimed + `))::bigint,
    percentile_disc(0.5) WITHIN GROUP (ORDER BY finished_at - started_at) FILTER (WHERE ` + summaryOKTimed + `)
FROM executions
WHERE org_id = ` + org + ` AND id >= ` + p.add(sinceID) + ` AND deleted_at IS NULL` + and, p.args
}
