package dispatchmgmt

// bulk.go implements the bulk run operations (daemon parity:
// /api/runs/bulk/{rerun,cancel,delete,restore}). Each fans a per-execution
// operation over an explicit list of execution IDs and returns a per-ID
// outcome so the dashboard can show partial success. The selector is the
// explicit-IDs mode only: the dashboard drives these from a checkbox
// selection over the rows it already shows, so the daemon's match-all+filter
// mode would be dead surface here.

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/oklog/ulid/v2"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
)

// BulkOutcome is the per-execution result of a bulk operation.
type BulkOutcome string

const (
	// BulkOutcomeOK means the operation applied to this execution.
	BulkOutcomeOK BulkOutcome = "ok"
	// BulkOutcomeSkipped means the execution was ineligible (e.g. rerun/cancel
	// of a row in the wrong state, delete of a non-terminal row). Not an error.
	BulkOutcomeSkipped BulkOutcome = "skipped"
	// BulkOutcomeNotFound means no such execution in this org.
	BulkOutcomeNotFound BulkOutcome = "not_found"
	// BulkOutcomeForbidden means the caller's scoped grants don't cover this
	// execution's task.
	BulkOutcomeForbidden BulkOutcome = "forbidden"
)

// BulkItemResult is one execution's outcome. NewExecutionID is set only by
// rerun, naming the freshly-enqueued execution. Reason says why a row was
// skipped, for the dashboard to show ("still running").
type BulkItemResult struct {
	ExecutionID    string
	Outcome        BulkOutcome
	NewExecutionID string
	Reason         string
}

// startBlockedReason words canStart's refusal for a skipped rerun.
func startBlockedReason(err error) string {
	switch {
	case errors.Is(err, ErrCannotDispatchService):
		return "a service's runs can't be rerun"
	case errors.Is(err, ErrTaskOutOfSync):
		return "its task is in the trash"
	case errors.Is(err, core.ErrManualTriggerOff):
		return "manual runs are off for its task"
	}
	return "its task can't start runs"
}

// BulkRerun re-enqueues each terminal execution as a fresh manual run reusing
// its task, input values, and priority. Non-terminal rows, rows of a task
// that can't start runs (a service, out of sync, on a disabled runner) and rows
// whose input values the task's parameters no longer accept are skipped; a
// disabled task still reruns, as a manual run of it starts. A
// row whose values differ from the task's own is forbidden unless inputs (the
// tasks a caller may choose input values for; nil: every task) covers its
// task, as a manual run sending them would be. Returns one result per input
// ID, in order.
func (s *Service) BulkRerun(ctx context.Context, orgID string, ids []string, inputs *domain.TaskScope) ([]BulkItemResult, error) {
	results := make([]BulkItemResult, 0, len(ids))
	cmds := map[int]msg.ExecutionEnqueueCmd{} // by index in results
	if err := s.withRepo(ctx, orgID, func(repo Repo) error {
		b := rerunBatch{s: s, orgID: orgID, repo: repo, inputs: inputs, tasks: map[string]*domain.Task{}, runnerOn: map[string]bool{}}
		for i, id := range ids {
			res := BulkItemResult{ExecutionID: id, Outcome: BulkOutcomeSkipped}
			if slices.Contains(ids[:i], id) {
				res.Reason = "listed twice"
				results = append(results, res)
				continue
			}
			cmd, err := b.plan(ctx, &res)
			if err != nil {
				return err
			}
			if cmd != nil {
				cmds[len(results)] = *cmd
			}
			results = append(results, res)
		}
		return nil
	}); err != nil {
		return nil, err
	}

	// Publish outside the repo scope.
	var failed error
	for i, id := range ids {
		cmd, ok := cmds[i]
		if !ok {
			continue
		}
		if err := s.publisher.PublishEnqueueCmd(ctx, orgID, cmd); err != nil {
			failed = err
			results[i] = failedItem(id)
		}
	}
	return s.finishBulk(ctx, orgID, "run.bulk_rerun", results, failed)
}

// rerunBatch decides the rows of one BulkRerun. It caches task and runner
// lookups: a selection is often many runs of the same task.
type rerunBatch struct {
	s        *Service
	orgID    string
	repo     Repo
	inputs   *domain.TaskScope
	tasks    map[string]*domain.Task // nil: deleted
	runnerOn map[string]bool
}

// plan decides one row: it returns the command that reruns res.ExecutionID,
// or nil with res's outcome and reason saying why it doesn't.
func (b *rerunBatch) plan(ctx context.Context, res *BulkItemResult) (*msg.ExecutionEnqueueCmd, error) {
	exec, err := b.repo.GetExecutionByID(ctx, res.ExecutionID)
	if errors.Is(err, core.ErrNotFound) {
		res.Outcome, res.Reason = BulkOutcomeNotFound, "not found"
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	// Rerunning a still-active run would double-execute the task; only
	// terminal runs are re-enqueued.
	if !exec.Status.IsTerminal() {
		res.Reason = "still running"
		return nil, nil
	}
	task, err := b.task(ctx, exec.TaskID)
	if err != nil {
		return nil, err
	}
	if task == nil {
		res.Reason = "its task was deleted"
		return nil, nil
	}
	if err := canStart(*task); err != nil {
		res.Reason = startBlockedReason(err)
		return nil, nil
	}
	on, err := b.runnerEnabled(ctx, task.RunnerID)
	if err != nil {
		return nil, err
	}
	if !on {
		res.Reason = "its runner is disabled"
		return nil, nil
	}
	if why := b.s.cantRun(b.orgID, task.RunnerID, task.Script); why != "" {
		res.Reason = "its runner " + why
		return nil, nil
	}
	// The old run's values against the task's current parameters, as
	// a manual run is checked: a parameter since made required or
	// narrowed to choices would otherwise fail on the runner.
	merged := domain.MergeInputValues(task.InputValues, exec.InputValues)
	if !maps.Equal(merged, task.InputValues) && !b.inputs.Allows(task.ID, task.RunnerID) {
		res.Outcome, res.Reason = BulkOutcomeForbidden, "choosing its input values needs permission"
		return nil, nil
	}
	if task.InputDefinition.ValidateValues(merged) != nil || len(task.InputDefinition.MissingRequired(merged)) > 0 {
		res.Reason = "its input values no longer fit the task's parameters"
		return nil, nil
	}
	res.Outcome = BulkOutcomeOK
	res.NewExecutionID = ulid.Make().String()
	return &msg.ExecutionEnqueueCmd{
		OrgID:       b.orgID,
		ExecutionID: res.NewExecutionID,
		TaskID:      exec.TaskID,
		TriggeredBy: string(domain.TriggerManual),
		InputValues: merged,
		Priority:    exec.Priority,
		RequestedAt: b.s.clock.Now().UTC(),
		UserID:      actorUserID(ctx),
	}, nil
}

// task returns the execution's task, nil when it was deleted.
func (b *rerunBatch) task(ctx context.Context, id string) (*domain.Task, error) {
	if task, ok := b.tasks[id]; ok {
		return task, nil
	}
	t, err := b.repo.GetTaskByID(ctx, id)
	switch {
	case errors.Is(err, core.ErrNotFound):
		b.tasks[id] = nil
	case err != nil:
		return nil, err
	default:
		b.tasks[id] = &t
	}
	return b.tasks[id], nil
}

// runnerEnabled reports whether the runner exists and is enabled.
func (b *rerunBatch) runnerEnabled(ctx context.Context, id string) (bool, error) {
	if on, ok := b.runnerOn[id]; ok {
		return on, nil
	}
	runner, err := b.repo.GetRunnerByID(ctx, id)
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		return false, err
	}
	b.runnerOn[id] = err == nil && runner.Enabled
	return b.runnerOn[id], nil
}

// BulkCancel stops each non-terminal execution, reusing the single-stop
// convergence. Already-terminal rows are skipped.
func (s *Service) BulkCancel(ctx context.Context, orgID string, ids []string) ([]BulkItemResult, error) {
	results := make([]BulkItemResult, 0, len(ids))
	var failed error
	for _, id := range ids {
		res := BulkItemResult{ExecutionID: id, Outcome: BulkOutcomeSkipped}
		exec, err := core.Query(ctx, s.repo, orgID, func(repo Repo) (domain.Execution, error) {
			return repo.GetExecutionByID(ctx, id)
		})
		if err != nil {
			if errors.Is(err, core.ErrNotFound) {
				res.Outcome, res.Reason = BulkOutcomeNotFound, "not found"
				results = append(results, res)
				continue
			}
			failed = err
			results = append(results, failedItem(id))
			continue
		}
		if exec.Status.IsTerminal() {
			res.Reason = "already finished"
			results = append(results, res)
			continue
		}
		if err := s.convergeStop(ctx, orgID, exec, ""); err != nil {
			failed = err
			results = append(results, failedItem(id))
			continue
		}
		res.Outcome = BulkOutcomeOK
		results = append(results, res)
	}
	return s.finishBulk(ctx, orgID, "run.bulk_stop", results, failed)
}

// BulkDelete soft-deletes each terminal execution. Non-terminal, absent, or
// already-deleted rows are skipped.
func (s *Service) BulkDelete(ctx context.Context, orgID string, ids []string) ([]BulkItemResult, error) {
	return s.bulkSoftDeleteToggle(ctx, orgID, ids, true)
}

// BulkRestore clears the soft-delete flag on each currently-deleted execution.
// Rows that are not deleted (or absent) are skipped.
func (s *Service) BulkRestore(ctx context.Context, orgID string, ids []string) ([]BulkItemResult, error) {
	return s.bulkSoftDeleteToggle(ctx, orgID, ids, false)
}

// bulkSoftDeleteToggle is the shared delete/restore loop: both are guarded
// single-row UPDATEs that report rows-affected, differing only in direction.
func (s *Service) bulkSoftDeleteToggle(ctx context.Context, orgID string, ids []string, del bool) ([]BulkItemResult, error) {
	results := make([]BulkItemResult, 0, len(ids))
	now := s.clock.Now().UTC()
	deleted := false
	var failed error
	if err := s.withRepo(ctx, orgID, func(repo Repo) error {
		for _, id := range ids {
			res := BulkItemResult{ExecutionID: id, Outcome: BulkOutcomeSkipped}
			var applied bool
			var err error
			if del {
				applied, err = repo.SoftDeleteExecution(ctx, id, now)
			} else {
				applied, err = repo.RestoreExecution(ctx, id, now)
			}
			switch {
			case err != nil:
				failed = err
				res = failedItem(id)
			case applied:
				res.Outcome = BulkOutcomeOK
				deleted = deleted || del
			case del:
				res.Reason = "still running, or already deleted"
			default:
				res.Reason = "not deleted"
			}
			results = append(results, res)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	// The scheduler's purge of trashed rows is a wake deadline of the org
	// (deleted_at + grace), and an idle org may be parked indefinitely: wake
	// it so its next park includes the new deadline. Restore needs nothing; a
	// stale earlier deadline just costs one empty pass. Best-effort.
	if deleted && s.wake != nil {
		s.wake.Bump(orgID, now.UnixMilli())
	}
	action := "run.bulk_restore"
	if del {
		action = "run.bulk_delete"
	}
	return s.finishBulk(ctx, orgID, action, results, failed)
}

// ForbiddenByScope returns the ids among ids whose execution scope doesn't
// allow (see domain.TaskScope). Absent ids aren't listed, so the operation
// reports them not_found.
func (s *Service) ForbiddenByScope(ctx context.Context, orgID string, ids []string, scope *domain.TaskScope) (map[string]bool, error) {
	forbidden := map[string]bool{}
	if scope == nil {
		return forbidden, nil
	}
	err := s.withRepo(ctx, orgID, func(repo Repo) error {
		for _, id := range ids {
			exec, err := repo.GetExecutionByID(ctx, id)
			switch {
			case errors.Is(err, core.ErrNotFound):
			case err != nil:
				return err
			case !scope.Allows(exec.TaskID, exec.RunnerID):
				forbidden[id] = true
			}
		}
		return nil
	})
	return forbidden, err
}

// failedItem is the result of a run whose operation failed.
func failedItem(id string) BulkItemResult {
	return BulkItemResult{ExecutionID: id, Outcome: BulkOutcomeSkipped, Reason: "the request failed, try again"}
}

// finishBulk audits one bulk operation as a single event naming the runs it
// changed (none: nothing to record) and returns its results. A rerun names the
// runs it reran. failed is the error of a run that got a failedItem: the
// operation as a whole fails with it only when it changed nothing, since the
// caller must learn of the runs it did change.
func (s *Service) finishBulk(ctx context.Context, orgID, action string, results []BulkItemResult, failed error) ([]BulkItemResult, error) {
	ids := []string{}
	for _, r := range results {
		if r.Outcome == BulkOutcomeOK {
			ids = append(ids, r.ExecutionID)
		}
	}
	if len(ids) == 0 {
		if failed != nil {
			return nil, fmt.Errorf("dispatchmgmt: %s: %w", action, failed)
		}
		return results, nil
	}
	if failed != nil {
		s.logger.Warn("dispatchmgmt: bulk operation failed for some runs", "action", action, "orgId", orgID, "err", failed)
	}
	s.record(ctx, orgID, domain.AuditEntry{Action: action, Details: map[string]any{"count": len(ids), "runIds": ids}})
	return results, nil
}

// ListTaskExecutions returns a task's non-deleted executions newest-first. It
// backs the task-scoped log search aggregation (which walks recent executions
// and greps each runner's live/recent log) and is a thin read wrapper over the
// repo: no business logic, so it stays here next to the other list helpers.
func (s *Service) ListTaskExecutions(ctx context.Context, orgID, taskID string, limit int) ([]domain.Execution, error) {
	out, err := core.Query(ctx, s.repo, orgID, func(repo Repo) ([]domain.Execution, error) {
		return repo.ListExecutionsByTaskID(ctx, taskID, domain.ExecutionListFilter{Limit: limit})
	})
	if err != nil {
		return nil, fmt.Errorf("dispatchmgmt: list task executions: %w", err)
	}
	return out, nil
}
