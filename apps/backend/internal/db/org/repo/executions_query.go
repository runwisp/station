package orgrepo

import (
	"context"
	"fmt"
	"time"

	"github.com/oklog/ulid/v2"

	orgsqlc "github.com/runwisp/station-backend/internal/db/org/sqlc"
	"github.com/runwisp/station-backend/internal/domain"
)

// ListActiveByConnection returns every execution still owned by the given
// connection (dispatched/running/stopping) of runnerID. Used by the
// disconnect consumer.
func (r *Repo) ListActiveByConnection(ctx context.Context, runnerID, connectionID string, limit int) ([]domain.Execution, error) {
	rows, err := r.q.ListActiveByConnection(ctx, orgsqlc.ListActiveByConnectionParams{
		OrgID:              r.orgID,
		RunnerID:           runnerID,
		RunnerConnectionID: &connectionID,
		Limit:              int64(limit),
	})
	if err != nil {
		return nil, err
	}
	return mapRows(rows, toDomainExecution)
}

// ListAckExpired returns unacked dispatches + in-flight stops whose
// ack/stop deadline has passed.
func (r *Repo) ListAckExpired(ctx context.Context, now time.Time, limit int) ([]domain.Execution, error) {
	ms := timeToEpochMS(now)
	rows, err := r.q.ListAckExpired(ctx, orgsqlc.ListAckExpiredParams{
		OrgID:       r.orgID,
		AckDeadline: &ms,
		Limit:       int64(limit),
	})
	if err != nil {
		return nil, err
	}
	return mapRows(rows, toDomainExecution)
}

// GetExecutionByID fetches an execution by primary key.
func (r *Repo) GetExecutionByID(ctx context.Context, id string) (domain.Execution, error) {
	row, err := r.q.GetExecutionByID(ctx, orgsqlc.GetExecutionByIDParams{OrgID: r.orgID, ID: id})
	if err != nil {
		return domain.Execution{}, mapNotFound(err)
	}
	return toDomainExecution(row)
}

// FindPendingRetryChild returns the still-pending retry child a parent
// execution spawned, or core.ErrNotFound when there is none. Used by the
// zombie-cancel path to suppress a double execution when a daemon keeps
// reporting a run the scheduler already gave up on and retried.
func (r *Repo) FindPendingRetryChild(ctx context.Context, parentID string) (domain.Execution, error) {
	row, err := r.q.FindPendingRetryChild(ctx, orgsqlc.FindPendingRetryChildParams{OrgID: r.orgID, RetryOfExecutionID: &parentID})
	if err != nil {
		return domain.Execution{}, mapNotFound(err)
	}
	return toDomainExecution(row)
}

// ListExecutionsByRunnerID returns a filtered, sorted page of executions for a
// runner. The zero-value filter yields the historical newest-first behavior.
func (r *Repo) ListExecutionsByRunnerID(ctx context.Context, runnerID string, f domain.ExecutionListFilter) ([]domain.Execution, error) {
	if runnerID == "" { // an empty scope would silently widen to org-wide
		return []domain.Execution{}, nil
	}
	f.RunnerID = runnerID
	return r.listExecutionsFiltered(ctx, f)
}

// ListPendingDue returns up to `limit` pending executions whose
// dispatch_after is NULL or <= now, ordered by priority then dispatch_after.
func (r *Repo) ListPendingDue(ctx context.Context, now time.Time, limit int) ([]domain.Execution, error) {
	ms := timeToEpochMS(now)
	rows, err := r.q.ListPendingDue(ctx, orgsqlc.ListPendingDueParams{
		OrgID:         r.orgID,
		DispatchAfter: &ms,
		Limit:         int64(limit),
	})
	if err != nil {
		return nil, err
	}
	return mapRows(rows, toDomainExecution)
}

// ListRunningExpired returns up to `limit` running executions whose
// expected_terminal_by has passed.
func (r *Repo) ListRunningExpired(ctx context.Context, now time.Time, limit int) ([]domain.Execution, error) {
	ms := timeToEpochMS(now)
	rows, err := r.q.ListRunningExpired(ctx, orgsqlc.ListRunningExpiredParams{
		OrgID:              r.orgID,
		ExpectedTerminalBy: &ms,
		Limit:              int64(limit),
	})
	if err != nil {
		return nil, err
	}
	return mapRows(rows, toDomainExecution)
}

// WakeCandidates reads every time-based worker duty in one statement.
func (r *Repo) WakeCandidates(ctx context.Context) (domain.WakeCandidates, error) {
	v, err := r.q.WakeCandidates(ctx, r.orgID)
	if err != nil {
		return domain.WakeCandidates{}, err
	}
	return domain.WakeCandidates{
		NextRunAt:       optEpochMS(v.NextRunAt),
		DispatchAfter:   optEpochMS(v.DispatchAfter),
		RunTimeout:      optEpochMS(v.RunTimeout),
		AckDeadline:     optEpochMS(v.AckDeadline),
		OldestDeletedAt: optEpochMS(v.OldestDeletedAt),
	}, nil
}

// optEpochMS maps WakeCandidates' -1 "no candidate" sentinel to nil.
func optEpochMS(ms int64) *time.Time {
	if ms < 0 {
		return nil
	}
	t := epochMSToTime(ms)
	return &t
}

// ActiveConcurrencyCounts returns the authoritative per-runner and per-task
// counts of slot-holding executions (dispatched/running/stopping), zero-filled
// for every runner/task that enforces a concurrency_limit. The worker syncs
// the concurrency counters from these each cycle; the zero-fill is what lets
// that sync repair a counter leaked all the way down to zero active rows
// (see the queries' doc comments), not just one still above zero.
func (r *Repo) ActiveConcurrencyCounts(ctx context.Context) (runners map[string]int, tasks map[string]int, err error) {
	runnerRows, err := r.q.ActiveConcurrencyByRunner(ctx, r.orgID)
	if err != nil {
		return nil, nil, err
	}
	taskRows, err := r.q.ActiveConcurrencyByTask(ctx, r.orgID)
	if err != nil {
		return nil, nil, err
	}
	runners = make(map[string]int, len(runnerRows))
	for _, row := range runnerRows {
		runners[row.RunnerID] = int(row.N)
	}
	tasks = make(map[string]int, len(taskRows))
	for _, row := range taskRows {
		tasks[row.TaskID] = int(row.N)
	}
	return runners, tasks, nil
}

// CountPendingByRunnerTask is the queue-cap input.
func (r *Repo) CountPendingByRunnerTask(ctx context.Context, runnerID, taskID string) (int, error) {
	n, err := r.q.CountPendingByRunnerTask(ctx, orgsqlc.CountPendingByRunnerTaskParams{
		OrgID:    r.orgID,
		RunnerID: runnerID,
		TaskID:   taskID,
	})
	if err != nil {
		return 0, err
	}
	return int(n), nil
}

// OldestPendingByRunnerTask returns the oldest pending execution for the
// (runner, task) pair, or core.ErrNotFound when none.
func (r *Repo) OldestPendingByRunnerTask(ctx context.Context, runnerID, taskID string) (domain.Execution, error) {
	row, err := r.q.OldestPendingByRunnerTask(ctx, orgsqlc.OldestPendingByRunnerTaskParams{
		OrgID:    r.orgID,
		RunnerID: runnerID,
		TaskID:   taskID,
	})
	if err != nil {
		return domain.Execution{}, mapNotFound(err)
	}
	return toDomainExecution(row)
}

// TerminateCandidateByRunnerTask returns the active sibling a
// concurrencyBehavior=terminate task stops: a stopping one if any, else the
// oldest dispatched/running one. core.ErrNotFound when the task has none.
func (r *Repo) TerminateCandidateByRunnerTask(ctx context.Context, runnerID, taskID string) (domain.Execution, error) {
	row, err := r.q.TerminateCandidateByRunnerTask(ctx, orgsqlc.TerminateCandidateByRunnerTaskParams{
		OrgID:    r.orgID,
		RunnerID: runnerID,
		TaskID:   taskID,
	})
	if err != nil {
		return domain.Execution{}, mapNotFound(err)
	}
	return toDomainExecution(row)
}

// ListExecutionsByTaskID returns a filtered, sorted page of executions for a
// task. The zero-value filter yields the historical newest-first behavior.
func (r *Repo) ListExecutionsByTaskID(ctx context.Context, taskID string, f domain.ExecutionListFilter) ([]domain.Execution, error) {
	if taskID == "" { // an empty scope would silently widen to org-wide
		return []domain.Execution{}, nil
	}
	f.TaskID = taskID
	return r.listExecutionsFiltered(ctx, f)
}

// SoftDeleteExecution marks a terminal execution as soft-deleted. Returns
// whether a row was affected (false = not terminal, already deleted, or
// absent) so the bulk caller can report per-id outcomes.
func (r *Repo) SoftDeleteExecution(ctx context.Context, id string, now time.Time) (bool, error) {
	ms := timeToEpochMS(now)
	n, err := r.q.SoftDeleteExecution(ctx, orgsqlc.SoftDeleteExecutionParams{
		OrgID:     r.orgID,
		DeletedAt: &ms,
		UpdatedAt: ms,
		ID:        id,
	})
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

