package orgrepo

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	orgsqlc "github.com/runwisp/station-backend/internal/db/org/sqlc"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/ptr"
	"github.com/runwisp/station-backend/internal/usage"
)

// RunUsage returns a run's CPU and memory history, oldest first.
func (r *Repo) RunUsage(ctx context.Context, executionID string) ([]domain.RunUsageChunk, error) {
	rows, err := r.q.ListExecutionUsage(ctx, orgsqlc.ListExecutionUsageParams{OrgID: r.orgID, ExecutionID: executionID})
	return mapRowsOK(rows, func(row orgsqlc.ListExecutionUsageRow) domain.RunUsageChunk {
		return domain.RunUsageChunk{Chunk: int(row.Chunk), StartAt: row.StartAt, Data: row.Data}
	}), err
}

// LastRunUsage returns the newest chunk of a run's history; one without data
// when there is none.
func (r *Repo) LastRunUsage(ctx context.Context, executionID string) (domain.RunUsageChunk, error) {
	row, err := r.q.LastExecutionUsage(ctx, orgsqlc.LastExecutionUsageParams{OrgID: r.orgID, ExecutionID: executionID})
	if err = mapNotFound(err); errors.Is(err, core.ErrNotFound) {
		return domain.RunUsageChunk{}, nil
	}
	return domain.RunUsageChunk{Chunk: int(row.Chunk), StartAt: row.StartAt, Data: row.Data}, err
}

// SaveRunUsage stores one chunk of a run's history, unless a longer copy of it
// is there. A run that is gone stores nothing.
func (r *Repo) SaveRunUsage(ctx context.Context, executionID string, c domain.RunUsageChunk) error {
	return r.q.SaveExecutionUsage(ctx, orgsqlc.SaveExecutionUsageParams{
		OrgID: r.orgID, ExecutionID: executionID, Chunk: int64(c.Chunk), StartAt: c.StartAt, Data: c.Data,
	})
}

// UsageRolledUntil is how far (Unix ms) a daemon's minutes are in its totals,
// until for one that never reported, which adds it.
func (r *Repo) UsageRolledUntil(ctx context.Context, runnerID, fingerprint string, until int64) (int64, error) {
	key := orgsqlc.UsageRolledUntilParams{OrgID: r.orgID, RunnerID: runnerID, Fingerprint: fingerprint}
	rolled, err := r.q.UsageRolledUntil(ctx, key)
	if !errors.Is(err, sql.ErrNoRows) {
		return rolled, err
	}
	return until, r.q.AddUsageDaemon(ctx, orgsqlc.AddUsageDaemonParams{
		OrgID: r.orgID, RunnerID: runnerID, Fingerprint: fingerprint, RolledUntil: until,
	})
}

// SetUsageRolledUntil records that the minutes before d.RolledUntil are in the totals.
func (r *Repo) SetUsageRolledUntil(ctx context.Context, d domain.UsageDaemon) error {
	return r.q.SetUsageRolledUntil(ctx, orgsqlc.SetUsageRolledUntilParams{
		OrgID: r.orgID, RunnerID: d.RunnerID, Fingerprint: d.Fingerprint, RolledUntil: d.RolledUntil,
	})
}

// AddUsageMinutes stores a daemon's report and returns whether it is new.
func (r *Repo) AddUsageMinutes(ctx context.Context, runnerID, fingerprint string, start int64, data []byte) (bool, error) {
	n, err := r.q.AddUsageMinutes(ctx, orgsqlc.AddUsageMinutesParams{
		OrgID: r.orgID, RunnerID: runnerID, Fingerprint: fingerprint, StartAt: start, Data: data,
	})
	return n > 0, err
}

// UsageMinutes returns a daemon's reports that start in [from, to), oldest first.
func (r *Repo) UsageMinutes(ctx context.Context, runnerID, fingerprint string, from, to int64) ([]domain.UsageRow, error) {
	rows, err := r.q.ListUsageMinutes(ctx, orgsqlc.ListUsageMinutesParams{
		OrgID: r.orgID, RunnerID: runnerID, Fingerprint: fingerprint, FromMs: from, ToMs: to,
	})
	return mapRowsOK(rows, func(row orgsqlc.ListUsageMinutesRow) domain.UsageRow {
		return domain.UsageRow{RunnerID: runnerID, StartAt: row.StartAt, Data: row.Data}
	}), err
}

// UsageTotals returns one row of a daemon's totals, nil when there is none.
func (r *Repo) UsageTotals(ctx context.Context, runnerID, fingerprint string, bucketHours int, start int64) ([]byte, error) {
	data, err := r.q.GetUsageTotals(ctx, orgsqlc.GetUsageTotalsParams{
		OrgID: r.orgID, RunnerID: runnerID, Fingerprint: fingerprint, BucketHours: int64(bucketHours), StartAt: start,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return data, err
}

// SaveUsageTotals writes one row of a daemon's totals.
func (r *Repo) SaveUsageTotals(ctx context.Context, fingerprint string, row domain.UsageRow) error {
	return r.q.SaveUsageTotals(ctx, orgsqlc.SaveUsageTotalsParams{
		OrgID: r.orgID, RunnerID: row.RunnerID, Fingerprint: fingerprint,
		BucketHours: int64(row.BucketHours), StartAt: row.StartAt, Data: row.Data,
	})
}

// DeleteOldUsageMinutes removes the reports that start before before and are in
// the totals.
func (r *Repo) DeleteOldUsageMinutes(ctx context.Context, before time.Time) error {
	return r.q.DeleteOldUsageMinutes(ctx, orgsqlc.DeleteOldUsageMinutesParams{OrgID: r.orgID, BeforeMs: timeToEpochMS(before)})
}

// StaleUsageDaemons returns the daemons with a report from before before that
// isn't in the totals.
func (r *Repo) StaleUsageDaemons(ctx context.Context, before time.Time) ([]domain.UsageDaemon, error) {
	rows, err := r.q.ListStaleUsageDaemons(ctx, orgsqlc.ListStaleUsageDaemonsParams{OrgID: r.orgID, BeforeMs: timeToEpochMS(before)})
	return mapRowsOK(rows, func(row orgsqlc.ListStaleUsageDaemonsRow) domain.UsageDaemon { return domain.UsageDaemon(row) }), err
}

// DeleteOldUsageTotals removes the totals from before before (days) and
// beforeMonth (months), and the daemons that reported nothing since before.
func (r *Repo) DeleteOldUsageTotals(ctx context.Context, before, beforeMonth time.Time) error {
	if err := r.q.DeleteOldUsageTotals(ctx, orgsqlc.DeleteOldUsageTotalsParams{
		OrgID: r.orgID, BeforeMs: timeToEpochMS(before), BeforeMonthMs: timeToEpochMS(beforeMonth),
	}); err != nil {
		return err
	}
	return r.q.DeleteSilentUsageDaemons(ctx, orgsqlc.DeleteSilentUsageDaemonsParams{OrgID: r.orgID, RolledUntil: timeToEpochMS(before)})
}

// ReadUsage returns the rows f picks.
func (r *Repo) ReadUsage(ctx context.Context, f domain.UsageFilter) ([]domain.UsageRow, error) {
	p := orgsqlc.ReadUsageParams{
		OrgID: r.orgID, BucketHours: int64(f.BucketHours), ToMs: f.To,
		FromMs:       f.From - (usage.Minutes * time.Minute).Milliseconds(),
		TotalsFromMs: f.From - f.MaxRow.Milliseconds(),
	}
	if f.RunnerIDs != nil {
		p.RunnersJson = new(idsJSON(f.RunnerIDs))
	}
	rows, err := r.q.ReadUsage(ctx, p)
	return mapRowsOK(rows, func(row orgsqlc.ReadUsageRow) domain.UsageRow {
		return domain.UsageRow{RunnerID: row.RunnerID, BucketHours: int(row.BucketHours), StartAt: row.StartAt, Data: row.Data}
	}), err
}

// LastUsage returns a runner's newest report, and how far its totals go when it
// has none left. Both are zero for a runner that never reported.
func (r *Repo) LastUsage(ctx context.Context, runnerID string) (row domain.UsageRow, rolledUntil int64, err error) {
	last, err := r.q.LastUsageMinutes(ctx, orgsqlc.LastUsageMinutesParams{OrgID: r.orgID, RunnerID: runnerID})
	if errors.Is(err, sql.ErrNoRows) {
		rolledUntil, err = r.q.LastUsageRoll(ctx, orgsqlc.LastUsageRollParams{OrgID: r.orgID, RunnerID: runnerID})
		return row, rolledUntil, err
	}
	return domain.UsageRow{RunnerID: runnerID, StartAt: last.StartAt, Data: last.Data}, 0, err
}

// UsageTasks returns the tasks with one of ids, and those of the runners with
// one of names. Only ID, RunnerID, Name, DisplayName and Kind are set.
func (r *Repo) UsageTasks(ctx context.Context, ids, runnerIDs, names []string) ([]domain.Task, error) {
	rows, err := r.q.ListUsageTasks(ctx, orgsqlc.ListUsageTasksParams{
		OrgID: r.orgID, IdsJson: idsJSON(ids), RunnersJson: idsJSON(runnerIDs), NamesJson: idsJSON(names),
	})
	return mapRowsOK(rows, func(row orgsqlc.ListUsageTasksRow) domain.Task {
		return domain.Task{
			ID: row.ID, RunnerID: row.RunnerID, Name: row.Name, DisplayName: row.DisplayName,
			Kind: domain.TaskKind(ptr.Deref(row.Kind)),
		}
	}), err
}

// ListRunUse ranks the runs f picks. Each comes with the medians of its task
// among them. from is when the oldest run looked at was created, zero when all
// that f asks for were.
//
// It reads a range of the primary key, idx_executions_task or
// idx_executions_runner, f.Newest rows at most, so a busy org's quarter costs no
// more than its week.
func (r *Repo) ListRunUse(ctx context.Context, f domain.RunUseFilter) (runs []domain.RunUse, from time.Time, err error) {
	var p params
	where := executionWhere(&p, r.orgID, domain.ExecutionListFilter{RunnerID: f.RunnerID, TaskIDs: f.TaskIDs, Scope: f.Scope})
	order := map[domain.RunUseSort]string{
		domain.RunUseByCPU: "cpu DESC, id DESC", domain.RunUseByMemory: "mem DESC, id DESC",
		domain.RunUseByPeak: "peak DESC, id DESC", domain.RunUseByLatest: "id DESC",
	}[f.Sort]
	if order == "" {
		return nil, from, fmt.Errorf("orgrepo: unknown run order %q", f.Sort)
	}
	query := `WITH recent AS MATERIALIZED (
    SELECT org_id, id, task_id, runner_id, task_counter, status, started_at, finished_at, cpu_time_ms AS cpu,
           COALESCE(memory_kib_seconds, 0) AS mem, COALESCE(peak_memory_bytes, 0) AS peak
    FROM executions WHERE ` + where + ` AND id >= ` + p.add(ulidLowerBound(f.Since)) + ` AND cpu_time_ms IS NOT NULL AND finished_at IS NOT NULL
    ORDER BY id DESC LIMIT ` + p.add(int64(f.Newest)) + `
), usual AS (
    SELECT task_id, percentile_disc(0.5) WITHIN GROUP (ORDER BY cpu) AS cpu,
           percentile_disc(0.5) WITHIN GROUP (ORDER BY mem) AS mem,
           percentile_disc(0.5) WITHIN GROUP (ORDER BY peak) AS peak
    FROM recent GROUP BY task_id
), top AS (SELECT * FROM recent ORDER BY ` + order + ` LIMIT ` + p.add(int64(f.Limit)) + `)
SELECT top.id, top.task_id, top.runner_id, top.task_counter, top.status, top.started_at, top.finished_at, top.cpu, top.mem, top.peak,
       usual.cpu, usual.mem, usual.peak,
       COALESCE((SELECT task_display_name(t.org_id, t.runner_id, t.id, t.name, t.compose_service) FROM tasks AS t WHERE t.org_id = top.org_id AND t.id = top.task_id), ''),
       CASE WHEN (SELECT count(*) FROM recent) >= ` + p.add(int64(f.Newest)) + ` THEN (SELECT min(id) FROM recent) ELSE '' END
FROM top JOIN usual ON usual.task_id = top.task_id
ORDER BY ` + strings.NewReplacer("cpu", "top.cpu", "mem", "top.mem", "peak", "top.peak", "id", "top.id").Replace(order)
	oldest := ""
	runs, err = queryRows(ctx, r, query, p.args, func(rows *sql.Rows) (domain.RunUse, error) {
		var u domain.RunUse
		var started, finished *int64
		err := rows.Scan(&u.ID, &u.TaskID, &u.RunnerID, &u.Number, &u.Status, &started, &finished,
			&u.Use.CPUMs, &u.Use.MemoryKiBSeconds, &u.Use.PeakMemoryBytes,
			&u.Usual.CPUMs, &u.Usual.MemoryKiBSeconds, &u.Usual.PeakMemoryBytes, &u.TaskName, &oldest)
		u.StartedAt, u.FinishedAt = nullableEpochMS(started), nullableEpochMS(finished)
		return u, err
	})
	if oldest != "" {
		from = executionCreatedAt(oldest, 0)
	}
	return runs, from, err
}
