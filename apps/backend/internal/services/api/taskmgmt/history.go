package taskmgmt

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/ptr"
)

// maxTaskChanges is how many changes a task's history keeps.
const maxTaskChanges = 50

const triggersField = "triggers"

// definitionField is one field of a task's definition: a field UpdateTask can
// change and domain.Task holds, found in both by its Go name.
type definitionField struct {
	key      string // its REST name
	in, task []int  // reflect index in UpdateTaskInput and in domain.Task
}

// definitionFields is every such field, so the history records and restores a
// field added to UpdateTaskInput and domain.Task without knowing about it
// (TestDefinitionFieldsCoverUpdateInput). Schedules and triggers live outside
// domain.Task; secrets are left out, so no version ever holds their values.
var definitionFields = func() []definitionField {
	var out []definitionField
	task := reflect.TypeFor[domain.Task]()
	for _, f := range reflect.VisibleFields(reflect.TypeFor[UpdateTaskInput]()) {
		tf, ok := task.FieldByName(f.Name)
		if !ok || f.Name == "RunnerID" || f.Name == "Secrets" {
			continue
		}
		out = append(out, definitionField{key: strings.ToLower(f.Name[:1]) + f.Name[1:], in: f.Index, task: tf.Index})
	}
	return out
}()

// taskVersion is a task's definition at one time, as task_changes stores it.
type taskVersion struct {
	// Fields are the definition's fields by REST name, encoded as domain.Task
	// holds them, plus schedules, triggers and, while a runwisp.toml task's
	// script follows its file, resolvedScript.
	Fields map[string]json.RawMessage `json:"fields"`
	// TOML marks a runwisp.toml task, and Overridden its overridden fields:
	// the rest followed the file.
	TOML       bool     `json:"toml,omitempty"`
	Overridden []string `json:"overridden,omitempty"`
	// SecretNames are the names of the secrets the task had.
	SecretNames []string `json:"secretNames,omitempty"`
	// HiddenEnv are the variables dropped from env, and Masked the fields with
	// text masked, because a value in them became a secret (scrub).
	HiddenEnv []string `json:"hiddenEnv,omitempty"`
	Masked    []string `json:"masked,omitempty"`
}

// versionTrigger is a trigger with its target's name, which outlives it.
type versionTrigger struct {
	TargetTaskID string                      `json:"targetTaskId"`
	TargetName   string                      `json:"targetName"`
	Condition    domain.TaskTriggerCondition `json:"condition"`
}

// newTaskVersion is t's definition; only, when not nil, limits it to those
// fields.
func newTaskVersion(t TaskWithChildren, only []string) taskVersion {
	v := taskVersion{
		Fields: map[string]json.RawMessage{}, TOML: t.Task.Sync != nil,
		Overridden: t.Task.OverriddenFields, SecretNames: secretNames(t.Task.Secrets),
	}
	put := func(key string, value any) {
		if only == nil || slices.Contains(only, key) {
			v.Fields[key] = mustJSON(value)
		}
	}
	src := reflect.ValueOf(t.Task)
	for _, f := range definitionFields {
		put(f.key, src.FieldByIndex(f.task).Interface())
	}
	if _, ok := v.Fields[overrideScript]; ok && v.TOML && !hasOverride(t.Task, overrideScript) {
		v.Fields["resolvedScript"] = mustJSON(t.Task.ResolvedScript)
	}
	put(overrideSchedules, schedulesAsInput(t.Schedules))
	triggers := make([]versionTrigger, len(t.Triggers))
	for i, tr := range t.Triggers {
		triggers[i] = versionTrigger{TargetTaskID: tr.TargetTaskID, TargetName: t.TargetNames[tr.TargetTaskID], Condition: tr.Condition}
	}
	put(triggersField, triggers)
	return v
}

// task decodes the version's fields; those it lacks are zero.
func (v taskVersion) task() (domain.Task, error) {
	fields := maps.Clone(v.Fields)
	// A null is the zero value, which a json.RawMessage would keep as "null".
	maps.DeleteFunc(fields, func(_ string, raw json.RawMessage) bool { return string(raw) == "null" })
	var t domain.Task
	if err := json.Unmarshal(mustJSON(fields), &t); err != nil {
		return domain.Task{}, fmt.Errorf("decode task version: %w", err)
	}
	t.OverriddenFields = v.Overridden
	if v.TOML {
		t.Sync = new("")
	}
	return t, nil
}

func (v taskVersion) schedules() (out []ScheduleInput, err error) {
	if raw, ok := v.Fields[overrideSchedules]; ok {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}

func (v taskVersion) triggers() (out []versionTrigger, err error) {
	if raw, ok := v.Fields[triggersField]; ok {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}

// newTaskChange is what one save's history entries share. Mint it inside the
// transaction, so of two racing saves the one that commits last sorts last.
func newTaskChange(action domain.TaskChangeAction, now time.Time) domain.TaskChange {
	return domain.TaskChange{ID: ulid.Make().String(), At: now, Action: action}
}

// loadChildren is t with its schedules and triggers, for the before and after
// of a change.
func loadChildren(ctx context.Context, tx Repo, t domain.Task) (TaskWithChildren, error) {
	out := TaskWithChildren{Task: t}
	var err error
	if out.Schedules, err = tx.ListSchedulesByTaskID(ctx, t.ID); err != nil {
		return out, fmt.Errorf("list schedules: %w", err)
	}
	if out.Triggers, err = tx.ListTaskTriggersBySource(ctx, t.ID); err != nil {
		return out, fmt.Errorf("list triggers: %w", err)
	}
	return out, nil
}

// recordChange adds c, the change from before to after, to the task's history;
// one that changed no field and no secret adds nothing. secrets is
// domain.SecretAudit's.
func recordChange(ctx context.Context, tx Repo, c domain.TaskChange, before, after TaskWithChildren, fields []string, secrets map[string]any) error {
	if len(fields) == 0 && secrets == nil {
		return nil
	}
	var targets []string
	for _, tr := range slices.Concat(before.Triggers, after.Triggers) {
		targets = append(targets, tr.TargetTaskID)
	}
	names, err := tx.TaskRefsByID(ctx, targets)
	if err != nil {
		return err
	}
	before.TargetNames, after.TargetNames = names, names
	c.TaskID, c.Fields = before.Task.ID, fields
	c.SecretsSet, _ = secrets["set"].([]string)
	c.SecretsRemoved, _ = secrets["removed"].([]string)
	c.Before = mustJSON(newTaskVersion(before, nil))
	c.After = mustJSON(newTaskVersion(after, ptr.OrEmpty(fields)))
	if err := tx.InsertTaskChange(ctx, c, maxTaskChanges); err != nil {
		return fmt.Errorf("record task change: %w", err)
	}
	return nil
}
