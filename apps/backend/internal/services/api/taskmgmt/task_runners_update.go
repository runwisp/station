package taskmgmt

import (
	"context"
	"errors"
	"fmt"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
)

// UpdateTaskOnRunners applies one edit to the copies of anchorID's task on
// runnerIDs, all in one transaction: a copy that refuses rolls back every
// copy, its error naming the runner. Each copy keeps its own schedule firing
// (replaceSchedules keeps a matching row's next run), and a runwisp.toml copy
// gets the edit as overrides, as UpdateTask does. When in.Triggers is set,
// triggers holds each runner's list (see ResolveTriggersOnRunners). Returns
// the copies in runnerIDs order.
func (s *Service) UpdateTaskOnRunners(ctx context.Context, orgID, anchorID string, runnerIDs []string, in UpdateTaskInput, triggers map[string][]TriggerInput) ([]TaskWithChildren, error) {
	if err := validateTaskFields(in); err != nil {
		return nil, err
	}
	var err error
	if in.sealed, err = s.sealPatch(in.Secrets); err != nil {
		return nil, err
	}
	return s.updateOnRunners(ctx, orgID, anchorID, runnerIDs, domain.TaskChange{Action: domain.TaskChangeUpdate}, func(_ Repo, t domain.Task) (UpdateTaskInput, error) {
		cin := in
		if in.Triggers != nil {
			list := triggers[t.RunnerID]
			cin.Triggers = &list
		}
		return cin, nil
	})
}

// updateOnRunners applies input's patch to each copy of anchorID's task on
// runnerIDs, in one transaction and as one change in their history: an update
// or a restore, as kind says. input may run more than once per copy.
func (s *Service) updateOnRunners(ctx context.Context, orgID, anchorID string, runnerIDs []string, kind domain.TaskChange, input func(tx Repo, t domain.Task) (UpdateTaskInput, error)) ([]TaskWithChildren, error) {
	if len(runnerIDs) == 0 {
		return nil, fmt.Errorf("%w: runnerIds required", ErrInvalid)
	}
	if len(runnerIDs) > maxCreateRunners {
		return nil, fmt.Errorf("%w: at most %d runners per request", ErrInvalid, maxCreateRunners)
	}
	now := s.clock.Now().UTC()
	var results []updateResult
	if err := s.withRepo(ctx, orgID, func(repo Repo) error {
		return repo.RunInTx(ctx, func(tx Repo) error {
			results = nil // reset on a retried attempt
			copies, err := copiesOnRunners(ctx, tx, anchorID, runnerIDs)
			if err != nil {
				return err
			}
			change := newTaskChange(kind.Action, now)
			change.RestoredFrom = kind.RestoredFrom
			for i, runnerID := range runnerIDs {
				in, err := input(tx, copies[i])
				if err != nil {
					return &RunnerError{RunnerID: runnerID, Err: err}
				}
				res, err := updateInTx(ctx, tx, copies[i].ID, in, change)
				if err != nil {
					return &RunnerError{RunnerID: runnerID, Err: err}
				}
				results = append(results, res)
			}
			return nil
		})
	}); err != nil {
		return nil, err
	}

	out := make([]TaskWithChildren, len(results))
	for i, res := range results {
		s.afterUpdate(ctx, orgID, res)
		out[i] = res.out
	}
	return out, nil
}

// copiesOnRunners resolves anchorID's task to its copy on each of runnerIDs,
// in that order. A trashed anchor has only itself.
func copiesOnRunners(ctx context.Context, repo Repo, anchorID string, runnerIDs []string) ([]domain.Task, error) {
	anchor, err := requireTask(ctx, repo, anchorID)
	if err != nil {
		return nil, err
	}
	byRunner := map[string]domain.Task{anchor.RunnerID: anchor}
	if !anchor.Trashed() {
		copies, err := repo.ListTasksByName(ctx, anchor.Name)
		if err != nil {
			return nil, err
		}
		for _, t := range copies {
			byRunner[t.RunnerID] = t
		}
	}
	out := make([]domain.Task, len(runnerIDs))
	seen := map[string]bool{}
	for i, runnerID := range runnerIDs {
		if seen[runnerID] {
			return nil, fmt.Errorf("%w: runner %s is listed twice", ErrInvalid, runnerID)
		}
		seen[runnerID] = true
		t, ok := byRunner[runnerID]
		if !ok {
			return nil, &RunnerError{RunnerID: runnerID, Err: ErrTaskNotFound}
		}
		out[i] = t
	}
	return out, nil
}

// ResolveTriggersOnRunners maps triggers, as written for anchorID's copy, to
// each of runnerIDs: a target on the anchor's runner becomes the task of the
// same name on that runner, so every copy triggers its own runner's task; a
// target on another runner stays as it is.
func (s *Service) ResolveTriggersOnRunners(ctx context.Context, orgID, anchorID string, runnerIDs []string, in []TriggerInput) (map[string][]TriggerInput, error) {
	out := make(map[string][]TriggerInput, len(runnerIDs))
	err := s.withRepo(ctx, orgID, func(repo Repo) error {
		anchor, err := requireTask(ctx, repo, anchorID)
		if err != nil {
			return err
		}
		for _, runnerID := range runnerIDs {
			out[runnerID] = make([]TriggerInput, 0, len(in))
		}
		for _, tr := range in {
			target, err := repo.GetTaskByID(ctx, tr.TargetTaskID)
			if errors.Is(err, core.ErrNotFound) {
				return fmt.Errorf("%w: %s", ErrUnknownTriggerTarget, tr.TargetTaskID)
			}
			if err != nil {
				return err
			}
			for _, runnerID := range runnerIDs {
				mapped := tr
				if target.RunnerID == anchor.RunnerID && runnerID != anchor.RunnerID {
					own, err := repo.GetTaskByRunnerName(ctx, runnerID, target.Name)
					if errors.Is(err, core.ErrNotFound) || (err == nil && own.Trashed()) {
						return &RunnerError{RunnerID: runnerID, Err: fmt.Errorf("%w: %s", ErrUnknownTriggerTarget, target.Name)}
					}
					if err != nil {
						return err
					}
					mapped.TargetTaskID = own.ID
				}
				out[runnerID] = append(out[runnerID], mapped)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
