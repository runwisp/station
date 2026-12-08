package taskmgmt

import (
	"context"
	"errors"
	"fmt"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/pagecursor"
)

// This file holds the read-path of the task service (gets and lists); the
// write-path (create/update/delete + schedule publishing) lives in tasks.go.
// The shared requireTask helper and TaskWithChildren type stay in tasks.go.

// TaskRunnerID returns the id of the runner a task belongs to. Backs the
// permission middleware's "runners.[<id>].tasks.verb" check on /tasks/{taskId}
// routes.
func (s *Service) TaskRunnerID(ctx context.Context, orgID, taskID string) (string, error) {
	var runnerID string
	err := s.withRepo(ctx, orgID, func(repo Repo) error {
		t, err := requireTask(ctx, repo, taskID)
		runnerID = t.RunnerID
		return err
	})
	return runnerID, err
}

// GetTask returns a task with its nested schedules and triggers.
func (s *Service) GetTask(ctx context.Context, orgID, taskID string) (TaskWithChildren, error) {
	var out TaskWithChildren
	if err := s.withRepo(ctx, orgID, func(repo Repo) error {
		t, err := requireTask(ctx, repo, taskID)
		if err != nil {
			return err
		}
		out.Task = t
		schedules, err := repo.ListSchedulesByTaskID(ctx, taskID)
		if err != nil {
			return err
		}
		out.Schedules = schedules
		triggers, err := repo.ListTaskTriggersBySource(ctx, taskID)
		if err != nil {
			return err
		}
		out.Triggers = triggers
		targets := make([]string, len(triggers))
		for i, tr := range triggers {
			targets[i] = tr.TargetTaskID
		}
		if out.TargetNames, err = repo.TaskRefsByID(ctx, targets); err != nil {
			return err
		}
		nr, err := repo.NextRunByTask(ctx, []string{taskID})
		if err != nil {
			return err
		}
		lr, err := repo.LatestExecByTask(ctx, []string{taskID})
		if err != nil {
			return err
		}
		if v, ok := nr[taskID]; ok {
			out.NextRun = &v
		}
		if v, ok := lr[taskID]; ok {
			out.LastRun = &v
		}
		return nil
	}); err != nil {
		return TaskWithChildren{}, err
	}
	return out, nil
}

// TaskPage is one page of the task list with what each row shows beyond the
// task: its soonest next run and its newest run, keyed by task id (a task
// with neither is absent). Total is set on the first page only, counted up
// to pagecursor.CountCap+1.
type TaskPage struct {
	Tasks   []domain.Task
	NextRun map[string]domain.TaskNextRun
	LastRun map[string]domain.TaskLatestRun
	More    bool
	Total   *int
}

// ListTaskPage reads one page of the task list, all on one connection. The
// next and last runs are read for the page's tasks only.
func (s *Service) ListTaskPage(ctx context.Context, orgID string, f domain.TaskListFilter) (TaskPage, error) {
	var out TaskPage
	if err := s.withRepo(ctx, orgID, func(repo Repo) error {
		limit := f.Limit
		f.Limit = limit + 1
		tasks, err := repo.ListTaskPage(ctx, f)
		if err != nil {
			return err
		}
		tasks, more := domain.TrimTaskPage(tasks, f.Sort, limit)
		ids := make([]string, len(tasks))
		for i, t := range tasks {
			ids[i] = t.ID
		}
		nr, err := repo.NextRunByTask(ctx, ids)
		if err != nil {
			return err
		}
		lr, err := repo.LatestExecByTask(ctx, ids)
		if err != nil {
			return err
		}
		out = TaskPage{Tasks: tasks, NextRun: nr, LastRun: lr, More: more}
		if f.After == nil {
			n, err := repo.CountTaskPage(ctx, f, pagecursor.CountCap+1)
			if err != nil {
				return err
			}
			out.Total = &n
		}
		return nil
	}); err != nil {
		return TaskPage{}, fmt.Errorf("taskmgmt: list tasks: %w", err)
	}
	return out, nil
}

// GetExecution returns a single execution by id, scoped to the task it
// belongs to. Returns ErrExecutionNotFound if missing or if the execution
// belongs to a different task.
func (s *Service) GetExecution(ctx context.Context, orgID, taskID, executionID string) (domain.Execution, error) {
	var out domain.Execution
	if err := s.withRepo(ctx, orgID, func(repo Repo) error {
		exec, err := repo.GetExecutionByID(ctx, executionID)
		if err != nil {
			if errors.Is(err, core.ErrNotFound) {
				return ErrExecutionNotFound
			}
			return err
		}
		if exec.TaskID != taskID {
			return ErrExecutionNotFound
		}
		out = exec
		return nil
	}); err != nil {
		return domain.Execution{}, err
	}
	return out, nil
}

// ListExecutionsByTask reads one page of the task's runs that f matches;
// total is set on the first page only.
func (s *Service) ListExecutionsByTask(ctx context.Context, orgID, taskID string, f domain.ExecutionListFilter) (execs []domain.Execution, more bool, total *int, err error) {
	err = s.withRepo(ctx, orgID, func(repo Repo) error {
		if _, err := requireTask(ctx, repo, taskID); err != nil {
			return err
		}
		f.TaskID = taskID
		var err error
		execs, more, total, err = pagecursor.Read(f.Limit, f.After == nil,
			func(limit int) ([]domain.Execution, error) {
				f := f
				f.Limit = limit
				return repo.ListExecutionsByTaskID(ctx, taskID, f)
			},
			func(limit int) (int, error) { return repo.CountExecutionsFiltered(ctx, f, limit) })
		return err
	})
	return execs, more, total, err
}

// ListUpcoming reads the org's soonest scheduled fires, scope narrowing them.
func (s *Service) ListUpcoming(ctx context.Context, orgID string, scope *domain.TaskScope, limit int) ([]domain.UpcomingRun, error) {
	var out []domain.UpcomingRun
	if err := s.withRepo(ctx, orgID, func(repo Repo) error {
		var err error
		out, err = repo.ListUpcoming(ctx, scope, limit)
		return err
	}); err != nil {
		return nil, fmt.Errorf("taskmgmt: list upcoming: %w", err)
	}
	return out, nil
}
