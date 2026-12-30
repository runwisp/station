package taskmgmt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
)

// ChangeOnCopy is one change of a task's history on one of its copies, and
// what restoring the version it replaced would do to that copy now.
type ChangeOnCopy struct {
	Change   domain.TaskChange
	RunnerID string
	// Before and After are the change (After holds only its fields); Now and
	// Restored are the copy today and once restored. Each one's Script is the
	// script it runs (effectiveScript).
	Before, After, Now, Restored TaskWithChildren
	// RestoreFields are the fields a restore would change, and RestoreTriggers
	// the trigger set it writes (nil: left alone).
	RestoreFields   []string
	RestoreTriggers *[]TriggerInput
	RestoreNotes
}

// RestoreNotes is what a restore can't bring back.
type RestoreNotes struct {
	// MissingSecrets are secrets the version had and the task lost: their
	// values are gone, so they must be set again.
	MissingSecrets []string
	// KeptSecrets are the task's secrets set since the version: they keep
	// their current value.
	KeptSecrets []string
	// MaskedFields keep their current value, as the version's held a value
	// that became a secret.
	MaskedFields []string
	// MissingTargets names the trigger targets that are gone.
	MissingTargets []string
}

// ListTaskChanges returns the history of taskIDs (one task's copies), newest
// first. A save on several copies is an entry on each, with one ID.
func (s *Service) ListTaskChanges(ctx context.Context, orgID string, taskIDs []string) ([]domain.TaskChange, error) {
	return core.Query(ctx, s.repo, orgID, func(repo Repo) ([]domain.TaskChange, error) {
		return repo.ListTaskChanges(ctx, taskIDs, maxTaskChanges)
	})
}

// GetTaskChange returns change changeID on each of taskIDs that has it.
func (s *Service) GetTaskChange(ctx context.Context, orgID, changeID string, taskIDs []string) ([]ChangeOnCopy, error) {
	return core.Query(ctx, s.repo, orgID, func(repo Repo) ([]ChangeOnCopy, error) {
		var out []ChangeOnCopy
		for _, id := range taskIDs {
			c, err := changeOnCopy(ctx, repo, changeID, id)
			if errors.Is(err, ErrChangeNotFound) {
				continue // the save left this copy out
			}
			if err != nil {
				return nil, err
			}
			out = append(out, c)
		}
		if len(out) == 0 {
			return nil, ErrChangeNotFound
		}
		return out, nil
	})
}

// RestoreTaskChange brings back, on the copies of anchorID's task on
// runnerIDs, the version changeID replaced: all or nothing, as an edit that
// itself lands in the history.
func (s *Service) RestoreTaskChange(ctx context.Context, orgID, anchorID, changeID string, runnerIDs []string) ([]TaskWithChildren, error) {
	kind := domain.TaskChange{Action: domain.TaskChangeRestore, RestoredFrom: changeID}
	return s.updateOnRunners(ctx, orgID, anchorID, runnerIDs, kind, func(tx Repo, t domain.Task) (UpdateTaskInput, error) {
		_, v, err := getChange(ctx, tx, t.ID, changeID)
		if err != nil {
			return UpdateTaskInput{}, err
		}
		in, _, err := restoreInput(ctx, tx, t, v)
		if err != nil {
			return in, err
		}
		check := in
		if in.scriptFromTOML {
			check.Script = nil // the config reference no request may send
		}
		return in, validateTaskFields(check)
	})
}

func getChange(ctx context.Context, repo Repo, taskID, changeID string) (domain.TaskChange, taskVersion, error) {
	var v taskVersion
	c, err := repo.GetTaskChange(ctx, taskID, changeID)
	if err != nil {
		return c, v, core.NotFoundAs(err, ErrChangeNotFound)
	}
	if err := json.Unmarshal(c.Before, &v); err != nil {
		return c, v, fmt.Errorf("decode task version: %w", err)
	}
	return c, v, nil
}

// restoreInput is the edit that brings version v back on task cur.
//
// Secrets are never touched: the version has only their names. On a
// runwisp.toml task it restores the overrides, not the file: a field that
// followed the file then goes back to the file's value of today, and the name
// and kind stay the file's. A field the version doesn't know (added to
// RunWisp since) stays as it is.
func restoreInput(ctx context.Context, repo Repo, cur domain.Task, v taskVersion) (UpdateTaskInput, RestoreNotes, error) {
	var in UpdateTaskInput
	var notes RestoreNotes
	old, err := v.task()
	if err != nil {
		return in, notes, err
	}
	snap, haveSnap := tomlSnapshot(cur)
	base := cur
	if haveSnap {
		base = tomlBase(cur, snap)
	}
	// follows: the field came from the file then, so it does again.
	follows := func(key string) bool {
		_, overridable := overrideFields[key]
		return cur.Sync != nil && v.TOML && (overridable || key == overrideSchedules) && !slices.Contains(v.Overridden, key)
	}
	fromVersion := func(key string) bool {
		if _, ok := v.Fields[key]; !ok {
			return false
		}
		if slices.Contains(v.Masked, key) {
			notes.MaskedFields = append(notes.MaskedFields, key)
			return false
		}
		return true
	}

	dst := reflect.ValueOf(&in).Elem()
	for _, f := range definitionFields {
		src := old
		switch {
		case cur.Sync != nil && (f.key == "name" || f.key == "kind"):
			continue
		case follows(f.key):
			src = base // without a stored TOML entry the field stays as it is
		case !fromVersion(f.key):
			continue
		case f.key == overrideEnv:
			src.Env = restoreEnv(old.Env, cur, v.HiddenEnv)
		}
		val := reflect.ValueOf(src).FieldByIndex(f.task)
		field := dst.FieldByIndex(f.in)
		switch {
		case val.Type() != field.Type(): // a plain field: the patch points at it
			field.Set(reflect.New(val.Type()))
			field.Elem().Set(val)
		case val.IsNil():
			in.Clear = append(in.Clear, f.key)
		default:
			field.Set(val)
		}
	}
	in.scriptFromTOML = follows(overrideScript)

	if follows(overrideSchedules) {
		if haveSnap {
			in.Schedules = &snap.Schedules
		}
	} else if fromVersion(overrideSchedules) {
		schedules, err := v.schedules()
		if err != nil {
			return in, notes, err
		}
		in.Schedules = &schedules
	}
	if fromVersion(triggersField) {
		if in.Triggers, notes.MissingTargets, err = restoreTriggers(ctx, repo, v); err != nil {
			return in, notes, err
		}
	}

	for _, name := range unionOverrides(v.SecretNames, v.HiddenEnv) {
		_, secret := cur.Secrets[name]
		plain := false
		if in.Env != nil {
			_, plain = (*in.Env)[name]
		}
		if !secret && !plain {
			notes.MissingSecrets = append(notes.MissingSecrets, name)
		}
	}
	return in, notes, nil
}

// restoreEnv is the version's variables, less those that are secrets now; one
// whose value was hidden keeps its current one.
func restoreEnv(env map[string]string, cur domain.Task, hidden []string) map[string]string {
	out := domain.MergeEnv(env, nil)
	maps.DeleteFunc(out, func(name, _ string) bool { _, ok := cur.Secrets[name]; return ok })
	for _, name := range hidden {
		if value, ok := cur.Env[name]; ok {
			out = domain.MergeEnv(out, map[string]string{name: value})
		}
	}
	return out
}

// restoreTriggers is the version's triggers, less those whose target is gone
// or became a service, whose names it returns.
func restoreTriggers(ctx context.Context, repo Repo, v taskVersion) (*[]TriggerInput, []string, error) {
	old, err := v.triggers()
	if err != nil {
		return nil, nil, err
	}
	out := []TriggerInput{}
	var gone []string
	for _, tr := range old {
		target, err := repo.GetTaskByID(ctx, tr.TargetTaskID)
		if err != nil && !errors.Is(err, core.ErrNotFound) {
			return nil, nil, err
		}
		if err != nil || target.Kind.IsService() {
			gone = append(gone, tr.TargetName)
			continue
		}
		out = append(out, TriggerInput{TargetTaskID: tr.TargetTaskID, Condition: tr.Condition})
	}
	return &out, gone, nil
}

// changeOnCopy reads change changeID of taskID and works out its restore
// without writing it.
func changeOnCopy(ctx context.Context, repo Repo, changeID, taskID string) (ChangeOnCopy, error) {
	c, before, err := getChange(ctx, repo, taskID, changeID)
	if err != nil {
		return ChangeOnCopy{}, err
	}
	out := ChangeOnCopy{Change: c}
	var after taskVersion
	if err := json.Unmarshal(c.After, &after); err != nil {
		return out, fmt.Errorf("decode task version: %w", err)
	}
	cur, err := requireTask(ctx, repo, taskID)
	if err != nil {
		return out, err
	}
	out.RunnerID = cur.RunnerID
	now, err := loadChildren(ctx, repo, cur)
	if err != nil {
		return out, err
	}
	in, notes, err := restoreInput(ctx, repo, cur, before)
	if err != nil {
		return out, err
	}
	out.RestoreNotes, out.RestoreTriggers = notes, in.Triggers

	restored := now
	restored.Task = applyTaskPatch(cur, in, cur.UpdatedAt)
	if cur.Sync != nil {
		restored.Task.OverriddenFields = diffOverrides(cur, restored.Task, in.Schedules, now.Schedules)
	}
	if in.Schedules != nil {
		restored.Schedules = scheduleRows(*in.Schedules)
	}
	if in.Triggers != nil {
		restored.Triggers = nil
		for _, tr := range *in.Triggers {
			restored.Triggers = append(restored.Triggers, domain.TaskTrigger{SourceTaskID: taskID, TargetTaskID: tr.TargetTaskID, Condition: tr.Condition})
		}
	}
	out.RestoreFields = changedFields(cur, restored.Task,
		!sameScheduleSet(schedulesAsInput(now.Schedules), schedulesAsInput(restored.Schedules)),
		!sameTriggers(now.Triggers, restored.Triggers))

	if out.Before, err = before.view(); err != nil {
		return out, err
	}
	if out.After, err = after.view(); err != nil {
		return out, err
	}
	names := maps.Clone(out.Before.TargetNames)
	maps.Copy(names, out.After.TargetNames)
	var targets []string
	for _, tr := range slices.Concat(now.Triggers, restored.Triggers) {
		targets = append(targets, tr.TargetTaskID)
	}
	live, err := repo.TaskRefsByID(ctx, targets)
	if err != nil {
		return out, err
	}
	maps.Copy(names, live)
	out.Now, out.Restored = now, restored
	for _, t := range []*TaskWithChildren{&out.Before, &out.After, &out.Now, &out.Restored} {
		t.TargetNames = names
		t.Task.Script = effectiveScript(t.Task)
	}
	out.KeptSecrets, err = secretsSetSince(ctx, repo, cur, changeID)
	return out, err
}

// view is v as the task it was.
func (v taskVersion) view() (TaskWithChildren, error) {
	t, err := v.task()
	schedules, serr := v.schedules()
	triggers, terr := v.triggers()
	out := TaskWithChildren{Task: t, Schedules: scheduleRows(schedules), TargetNames: map[string]string{}}
	for _, tr := range triggers {
		out.Triggers = append(out.Triggers, domain.TaskTrigger{TargetTaskID: tr.TargetTaskID, Condition: tr.Condition})
		out.TargetNames[tr.TargetTaskID] = tr.TargetName
	}
	return out, errors.Join(err, serr, terr)
}

// secretsSetSince lists cur's secrets that change changeID or a later one set.
func secretsSetSince(ctx context.Context, repo Repo, cur domain.Task, changeID string) ([]string, error) {
	changes, err := repo.ListTaskChanges(ctx, []string{cur.ID}, maxTaskChanges)
	if err != nil {
		return nil, err
	}
	var set []string
	for _, c := range changes {
		if c.ID >= changeID {
			set = append(set, c.SecretsSet...)
		}
	}
	set = unionOverrides(nil, set)
	return slices.DeleteFunc(set, func(name string) bool { _, ok := cur.Secrets[name]; return !ok }), nil
}
