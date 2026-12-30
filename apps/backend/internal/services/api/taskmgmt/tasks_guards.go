package taskmgmt

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
)

// requireNoSchedules refuses a service that would end up with schedules: the
// ones the patch sends, or, when it sends none, the ones the task keeps.
func requireNoSchedules(ctx context.Context, tx Repo, taskID string, in *[]ScheduleInput) error {
	if in != nil {
		if len(*in) > 0 {
			return ErrServiceSchedules
		}
		return nil
	}
	kept, err := tx.ListSchedulesByTaskID(ctx, taskID)
	if err != nil {
		return fmt.Errorf("list schedules: %w", err)
	}
	if len(kept) > 0 {
		return ErrServiceSchedules
	}
	return nil
}

// checkEditable refuses the edits a task's source rules out. A trashed task
// is frozen until its TOML revives it. A TOML task's name is its sync
// identity and its kind follows the TOML. No task takes a reference to a TOML
// task as its script: on a Station task that would be a second, unmanaged
// copy of one; a task that already holds one keeps it.
func checkEditable(existing domain.Task, in UpdateTaskInput) error {
	if existing.Trashed() {
		return ErrTaskTrashed
	}
	// Only the sync stores a reference to a TOML task (see configScript); the
	// API never shows one, so it may not send one either. Resetting a script
	// override goes through ClearTaskOverrides, or a restore. Resending a
	// task's own script is a no-op, not an edit.
	if in.Script != nil && !in.scriptFromTOML && domain.IsConfigScript(*in.Script) && !sameScript(*in.Script, existing.Script) {
		return fmt.Errorf("%w: a script can't reference a runwisp.toml task; reset the script override instead", ErrInvalid)
	}
	if existing.Sync != nil {
		if in.Name != nil && *in.Name != existing.Name {
			return fmt.Errorf("%w: rename a runwisp.toml task in the TOML", ErrInvalid)
		}
		if in.Kind != nil && *in.Kind != existing.Kind {
			return fmt.Errorf("%w: change a runwisp.toml task's kind in the TOML", ErrInvalid)
		}
	}
	return nil
}

// checkParamsFollowScript refuses new parameters on a TOML task that runs its
// TOML's command: the daemon runs its own task then, with the parameters the
// TOML declares, and refuses a value for any other.
func checkParamsFollowScript(existing, patched domain.Task) error {
	params := overrideFields[overrideInputDefinition]
	if !domain.IsConfigScript(patched.Script) || reflect.DeepEqual(params(patched), params(existing)) {
		return nil
	}
	if snap, ok := tomlSnapshot(existing); ok && reflect.DeepEqual(params(patched), params(tomlBase(patched, snap))) {
		return nil
	}
	return fmt.Errorf("%w: the parameters follow the command in runwisp.toml; override the script to change them", ErrInvalid)
}

// checkNameFree refuses a name another task of the runner holds, live or in
// the trash.
func checkNameFree(ctx context.Context, tx Repo, runnerID, name string) error {
	holder, err := tx.GetTaskByRunnerName(ctx, runnerID, name)
	switch {
	case errors.Is(err, core.ErrNotFound):
		return nil
	case err != nil:
		return err
	case holder.Trashed():
		return ErrNameInTrash
	default:
		return ErrTaskNameConflict
	}
}

// requireTask fetches a task by id, translating the repo's not-found sentinel
// into ErrTaskNotFound. Every task-scoped operation gates on it, so the
// mapping lives here once rather than at each call site.
func requireTask(ctx context.Context, repo Repo, taskID string) (domain.Task, error) {
	t, err := repo.GetTaskByID(ctx, taskID)
	if err != nil {
		return domain.Task{}, core.NotFoundAs(err, ErrTaskNotFound)
	}
	return t, nil
}
