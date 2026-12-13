package taskmgmt

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
)

// UpdateTask applies a partial patch + (optional) full schedule/trigger
// replace-all. RunnerID is immutable. Publishes events.schedule.{orgID}.*
// when the schedule set changed.
func (s *Service) UpdateTask(ctx context.Context, orgID, taskID string, in UpdateTaskInput) (TaskWithChildren, error) {
	if err := validateUpdate(in); err != nil {
		return TaskWithChildren{}, err
	}
	var err error
	if in.sealed, err = s.sealPatch(in.Secrets); err != nil {
		return TaskWithChildren{}, err
	}

	now := s.clock.Now().UTC()

	var res updateResult
	if err := s.withRepo(ctx, orgID, func(repo Repo) error {
		return repo.RunInTx(ctx, func(tx Repo) error {
			var err error
			res, err = updateInTx(ctx, tx, taskID, in, now)
			return err
		})
	}); err != nil {
		return TaskWithChildren{}, err
	}
	s.afterUpdate(ctx, orgID, res)
	return res.out, nil
}

// validateUpdate checks the fields an update sets, before any read.
func validateUpdate(in UpdateTaskInput) error {
	return validateTaskFields(taskFields{
		Description:         in.Description,
		Script:              in.Script,
		Env:                 in.Env,
		Distribution:        in.Distribution,
		ConcurrencyBehavior: in.ConcurrencyBehavior,
		RestartPolicy:       in.RestartPolicy,
		RetryBackoff:        in.RetryBackoff,
		CatchUp:             in.CatchUp,
		MaxCatchUpRuns:      in.MaxCatchUpRuns,
		Jitter:              in.Jitter,
		Kind:                in.Kind,
		Instances:           in.Instances,
		RestartBackoff:      in.RestartBackoff,
		RetentionRuns:       in.RetentionRuns,
		RetentionInterval:   in.RetentionInterval,
		Schedules:           in.Schedules,
		Triggers:            in.Triggers,
		InputDefinition:     in.InputDefinition,
		Failures:            in.Failures,
	})
}

// updateResult is what one task's update leaves for afterUpdate.
type updateResult struct {
	out               TaskWithChildren
	schedulesChange   bool
	concurrencyChange bool
	afterHasSched     bool
	// fields is what the update changed, for the audit entry, and secrets
	// the names it set and removed.
	fields  []string
	secrets map[string]any
}

// updateInTx applies the patch to one task inside the caller's transaction.
// It builds its result from scratch, so a retried transaction starts clean.
func updateInTx(ctx context.Context, tx Repo, taskID string, in UpdateTaskInput, now time.Time) (updateResult, error) {
	var res updateResult
	out := &res.out
	existing, err := requireTask(ctx, tx, taskID)
	if err != nil {
		return res, err
	}
	if in.RunnerID != nil && *in.RunnerID != "" && *in.RunnerID != existing.RunnerID {
		return res, ErrRunnerIDImmutable
	}
	if err := checkEditable(existing, in); err != nil {
		return res, err
	}

	patched := applyTaskPatch(existing, in, now)
	if err := applySecrets(&patched, in.sealed); err != nil {
		return res, err
	}
	if err := checkPatched(ctx, tx, existing, patched, in); err != nil {
		return res, err
	}

	var prevSchedules []domain.Schedule
	out.Schedules, prevSchedules, res.schedulesChange, err = updateSchedules(ctx, tx, existing, in, now)
	if err != nil {
		return res, err
	}
	res.afterHasSched = len(out.Schedules) > 0

	// Pin the fields now off their TOML value so later syncs keep them
	// (see buildSyncedTask). The running/stopped dimension is owned by
	// desired_state and is never a key.
	if existing.Sync != nil {
		patched.OverriddenFields = diffOverrides(existing, patched, in.Schedules, prevSchedules)
	}

	if in.Name != nil && *in.Name != existing.Name {
		if err := checkNameFree(ctx, tx, existing.RunnerID, *in.Name); err != nil {
			return res, err
		}
	}

	updated, err := tx.UpdateTask(ctx, patched)
	if err != nil {
		return res, fmt.Errorf("update task: %w", err)
	}
	out.Task = updated

	if concurrencyChanged(existing, updated) {
		if err := tx.RewindQueuedByRunner(ctx, existing.RunnerID, now); err != nil {
			return res, fmt.Errorf("rewind queued: %w", err)
		}
		res.concurrencyChange = true
	}

	var triggersChange bool
	if out.Triggers, triggersChange, err = updateTriggers(ctx, tx, taskID, in); err != nil {
		return res, err
	}

	res.fields = changedFields(existing, updated, res.schedulesChange, triggersChange)
	res.secrets = domain.SecretAudit(existing.Secrets, in.sealed)
	return res, nil
}

// checkPatched checks the patched task against its inputs, kind and runner.
func checkPatched(ctx context.Context, tx Repo, existing, patched domain.Task, in UpdateTaskInput) error {
	if in.InputDefinition != nil || in.InputValues != nil {
		if err := validateInputValues(patched.InputDefinition, patched.InputValues); err != nil {
			return err
		}
	}

	// The scheduler never fires a service, so it may not keep (or gain)
	// schedules, also when a task is turned into one.
	if patched.Kind.IsService() {
		if err := requireNoSchedules(ctx, tx, existing.ID, in.Schedules); err != nil {
			return err
		}
	}

	// A new script must suit the runner. A script override runs Station's
	// def instead of the TOML task, which a runner without Station dispatch
	// rejects.
	if domain.IsConfigScript(patched.Script) || sameScript(patched.Script, existing.Script) {
		return nil
	}
	runner, err := tx.GetRunnerByID(ctx, existing.RunnerID)
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		return err
	}
	if existing.Sync != nil && runner.StationDispatch != nil && !*runner.StationDispatch {
		return ErrStationDispatchOff
	}
	return checkRunnerCanRun(runner, patched.Script)
}

// updateSchedules replaces the task's schedules when the update sets them,
// and returns the task's schedules after it. prev is what a synced task had
// before: without a stored TOML entry, diffOverrides compares the edit with
// the schedules it replaces.
func updateSchedules(ctx context.Context, tx Repo, existing domain.Task, in UpdateTaskInput, now time.Time) (schedules, prev []domain.Schedule, changed bool, err error) {
	if in.Schedules == nil {
		schedules, err = tx.ListSchedulesByTaskID(ctx, existing.ID)
		if err != nil {
			return nil, nil, false, fmt.Errorf("list schedules: %w", err)
		}
		return schedules, nil, false, nil
	}
	if existing.Sync != nil {
		if prev, err = tx.ListSchedulesByTaskID(ctx, existing.ID); err != nil {
			return nil, nil, false, fmt.Errorf("list schedules: %w", err)
		}
	}
	schedules, changed, err = replaceSchedules(ctx, tx, existing.ID, *in.Schedules, false, now)
	if err != nil {
		return nil, nil, false, err
	}
	return schedules, prev, changed, nil
}

// updateTriggers replaces the task's triggers when the update sets them,
// and returns the task's triggers after it.
func updateTriggers(ctx context.Context, tx Repo, taskID string, in UpdateTaskInput) ([]domain.TaskTrigger, bool, error) {
	before, err := tx.ListTaskTriggersBySource(ctx, taskID)
	if err != nil {
		return nil, false, fmt.Errorf("list triggers: %w", err)
	}
	if in.Triggers == nil {
		return before, false, nil
	}
	if err := tx.DeleteTaskTriggersBySource(ctx, taskID); err != nil {
		return nil, false, fmt.Errorf("delete triggers: %w", err)
	}
	triggers, err := insertTriggers(ctx, tx, taskID, *in.Triggers)
	if err != nil {
		return nil, false, err
	}
	return triggers, !sameTriggers(before, triggers), nil
}

// afterUpdate publishes what a committed task update changed.
func (s *Service) afterUpdate(ctx context.Context, orgID string, res updateResult) {
	out := res.out
	if res.schedulesChange {
		subj := msg.TopicScheduleUpsert(orgID)
		if !res.afterHasSched {
			subj = msg.TopicScheduleDelete(orgID)
		}
		s.publishSchedule(ctx, subj, msg.ScheduleEvent{OrgID: orgID, TaskID: out.Task.ID})
	} else if res.concurrencyChange {
		s.bumpWake(ctx, orgID)
	}
	// Re-declare the updated service so a config edit (instances, env, backoff)
	// reaches the daemon's supervisor. Disabling it stops it; enabling it again
	// brings back the state the operator last asked for.
	if out.Task.Kind.IsService() {
		s.publishServiceApply(ctx, orgID, out.Task)
	}
	s.recordTask(ctx, orgID, "task.update", out.Task, updateDetails(res.fields, res.secrets))
}

// concurrencyChanged reports whether a task edit can change who may hold a
// concurrency slot (and so must hand queued executions a fresh decision).
func concurrencyChanged(before, after domain.Task) bool {
	return before.ConcurrencyBehavior != after.ConcurrencyBehavior ||
		(before.ConcurrencyLimit == nil) != (after.ConcurrencyLimit == nil) ||
		(before.ConcurrencyLimit != nil && *before.ConcurrencyLimit != *after.ConcurrencyLimit)
}
