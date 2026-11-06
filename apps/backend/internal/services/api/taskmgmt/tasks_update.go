package taskmgmt

import (
	"context"
	"fmt"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
)

// UpdateTask applies a partial patch + (optional) full schedule/trigger
// replace-all. RunnerID is immutable. Publishes events.schedule.{orgID}.*
// when the schedule set changed.
func (s *Service) UpdateTask(ctx context.Context, orgID, taskID string, in UpdateTaskInput) (TaskWithChildren, error) {
	if err := validateTaskFields(taskFields{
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
	}); err != nil {
		return TaskWithChildren{}, err
	}

	now := s.clock.Now().UTC()

	var (
		out               TaskWithChildren
		schedulesChange   bool
		concurrencyChange bool
		afterHasSched     bool
	)
	if err := s.withRepo(ctx, orgID, func(repo Repo) error {
		return repo.RunInTx(ctx, func(tx Repo) error {
			// Reset on a retried attempt.
			out, schedulesChange, concurrencyChange, afterHasSched = TaskWithChildren{}, false, false, false
			existing, err := requireTask(ctx, tx, taskID)
			if err != nil {
				return err
			}
			if in.RunnerID != nil && *in.RunnerID != "" && *in.RunnerID != existing.RunnerID {
				return ErrRunnerIDImmutable
			}
			if err := checkEditable(existing, in); err != nil {
				return err
			}

			patched := applyTaskPatch(existing, in, now)

			if in.InputDefinition != nil || in.InputValues != nil {
				if err := validateInputValues(patched.InputDefinition, patched.InputValues); err != nil {
					return err
				}
			}

			// The scheduler never fires a service, so it may not keep (or gain)
			// schedules, also when a task is turned into one.
			if patched.Kind.IsService() {
				if err := requireNoSchedules(ctx, tx, taskID, in.Schedules); err != nil {
					return err
				}
			}

			// A script override runs Station's def instead of the TOML task,
			// which a runner without Station dispatch rejects.
			if existing.Sync != nil && !isConfigScript(patched.Script) && !sameScript(patched.Script, existing.Script) {
				runner, err := tx.GetRunnerByID(ctx, existing.RunnerID)
				if err != nil {
					return err
				}
				if runner.StationDispatch != nil && !*runner.StationDispatch {
					return ErrStationDispatchOff
				}
			}

			// Without a stored TOML entry, diffOverrides compares the edit with
			// the schedules it replaces.
			var prevSchedules []domain.Schedule
			if in.Schedules != nil {
				if existing.Sync != nil {
					if prevSchedules, err = tx.ListSchedulesByTaskID(ctx, taskID); err != nil {
						return fmt.Errorf("list schedules: %w", err)
					}
				}
				schedules, changed, err := replaceSchedules(ctx, tx, taskID, *in.Schedules, false, now)
				if err != nil {
					return err
				}
				out.Schedules = schedules
				afterHasSched = len(schedules) > 0
				schedulesChange = changed
			} else {
				schedules, err := tx.ListSchedulesByTaskID(ctx, taskID)
				if err != nil {
					return fmt.Errorf("list schedules: %w", err)
				}
				out.Schedules = schedules
				afterHasSched = len(schedules) > 0
			}

			// Pin the fields now off their TOML value so later syncs keep them
			// (see buildSyncedTask). The running/stopped dimension is owned by
			// desired_state and is never a key.
			if existing.Sync != nil {
				patched.OverriddenFields = diffOverrides(existing, patched, in.Schedules, prevSchedules)
			}

			if in.Name != nil && *in.Name != existing.Name {
				if err := checkNameFree(ctx, tx, existing.RunnerID, *in.Name); err != nil {
					return err
				}
			}

