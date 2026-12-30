package taskshandlers

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/httpx"
	"github.com/runwisp/station-backend/internal/platform/ptr"
	"github.com/runwisp/station-backend/internal/services/api/taskmgmt"
)

// TaskChangeDTO is one saved change to a task, on every copy it reached. It
// doesn't say who made it: that is the audit log's, which is licensed.
type TaskChangeDTO struct {
	ID             string    `json:"id"`
	At             time.Time `json:"at"`
	Action         string    `json:"action" enum:"update,reset,restore,adopt" doc:"update: an edit; reset: overrides put back to runwisp.toml; restore: an earlier version brought back; adopt: a runwisp.toml task took over the Station task of its name"`
	Fields         []string  `json:"fields" doc:"the fields it changed, keyed like the task's JSON fields"`
	SecretsSet     []string  `json:"secretsSet" doc:"names of the secrets it set; no value is ever kept"`
	SecretsRemoved []string  `json:"secretsRemoved"`
	RestoredFrom   string    `json:"restoredFrom,omitempty" doc:"for a restore: the change whose replaced version it brought back"`
	RunnerIDs      []string  `json:"runnerIds" doc:"the runners whose copy it changed, of those the caller can read"`
}

// FieldChangeDTO is one field's value before and after, shaped like the
// task's own field; schedules and triggers are lists of {cron, timezone,
// enabled, inputValues} and {targetTaskId, targetName, condition}.
type FieldChangeDTO struct {
	Field string `json:"field"`
	From  any    `json:"from,omitempty"`
	To    any    `json:"to,omitempty"`
}

// TaskChangeCopyDTO is a change on one runner's copy, and what restoring the
// version it replaced would do to that copy now.
type TaskChangeCopyDTO struct {
	TaskID         string           `json:"taskId"`
	RunnerID       string           `json:"runnerId"`
	Changed        []FieldChangeDTO `json:"changed" doc:"what the change did"`
	Restore        []FieldChangeDTO `json:"restore" doc:"what restoring would change now; empty when nothing would"`
	MissingSecrets []string         `json:"missingSecrets" doc:"secrets the version had and the task no longer has; a restore can't bring them back"`
	KeptSecrets    []string         `json:"keptSecrets" doc:"secrets set since the version; a restore leaves them as they are"`
	MaskedFields   []string         `json:"maskedFields" doc:"fields a restore leaves as they are, because the version's held a value that has since become a secret"`
	MissingTargets []string         `json:"missingTargets" doc:"trigger targets that no longer exist; a restore leaves them out"`
}

// ListTaskChangesInput captures /orgs/{orgId}/tasks/{taskId}/changes.
type ListTaskChangesInput struct {
	TaskPathInput
	RunnerIDs []string `query:"runnerId,explode" maxItems:"200" doc:"only changes to the copies on these runners; every copy the caller can read when omitted"`
}

// ListTaskChangesOutput is a task's history, newest first.
type ListTaskChangesOutput struct {
	Body struct {
		Changes []TaskChangeDTO `json:"changes"`
	}
}

// GetTaskChangeInput captures one change of a task.
type GetTaskChangeInput struct {
	ListTaskChangesInput
	ChangeID string `path:"changeId"`
}

// GetTaskChangeOutput is one change on each copy it reached.
type GetTaskChangeOutput struct {
	Body struct {
		Copies []TaskChangeCopyDTO `json:"copies"`
	}
}

// RestoreTaskChangeInput picks the copies to restore.
type RestoreTaskChangeInput struct {
	TaskPathInput
	ChangeID string `path:"changeId"`
	Body     struct {
		RunnerIDs []string `json:"runnerIds" minItems:"1" maxItems:"200" doc:"the runners whose copy to restore"`
	}
}

func registerChanges(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "tasks-list-changes",
		Method:      http.MethodGet,
		Path:        "/api/v1/orgs/{orgId}/tasks/{taskId}/changes",
		Summary:     "List a task's changes",
		Description: "The saved changes to the task's definition, newest first: the last 50. One save on several runners is one change. Who made it is in the audit log, whose event has the change's id as details.changeId.",
		Tags:        []string{"tasks"},
		Metadata:    middleware.Needs("tasks.read"),
	}, func(ctx context.Context, in *ListTaskChangesInput) (*ListTaskChangesOutput, error) {
		runners, ids, err := changeCopies(ctx, deps, in, "tasks.read")
		if err != nil {
			return nil, err
		}
		changes, err := deps.Service.ListTaskChanges(ctx, in.OrgID, ids)
		if err != nil {
			return nil, mapErr(err)
		}
		out := &ListTaskChangesOutput{}
		out.Body.Changes = toTaskChangeDTOs(changes, runners)
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "tasks-get-change",
		Method:      http.MethodGet,
		Path:        "/api/v1/orgs/{orgId}/tasks/{taskId}/changes/{changeId}",
		Summary:     "Get a task change",
		Description: "What one change did to each copy of the task, and what restoring the version it replaced would do now.",
		Tags:        []string{"tasks"},
		Metadata:    middleware.Needs("tasks.read"),
	}, func(ctx context.Context, in *GetTaskChangeInput) (*GetTaskChangeOutput, error) {
		_, ids, err := changeCopies(ctx, deps, &in.ListTaskChangesInput, "tasks.read")
		if err != nil {
			return nil, err
		}
		copies, err := deps.Service.GetTaskChange(ctx, in.OrgID, in.ChangeID, ids)
		if err != nil {
			return nil, mapErr(err)
		}
		out := &GetTaskChangeOutput{}
		out.Body.Copies = httpx.MapSlice(copies, toTaskChangeCopyDTO)
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "tasks-restore-change",
		Method:      http.MethodPost,
		Path:        "/api/v1/orgs/{orgId}/tasks/{taskId}/changes/{changeId}/restore",
		Summary:     "Restore the version a change replaced",
		Description: "Puts the task back to how it was before the change, on each of runnerIds, all or nothing. It is an edit like any other: " +
			"it needs the same permissions and lands in the changes itself. Secrets keep their current values. " +
			"On a runwisp.toml task it restores the overrides; fields that weren't overridden follow the file.",
		Tags:     []string{"tasks"},
		Metadata: middleware.Needs("tasks.manage.edit"),
	}, func(ctx context.Context, in *RestoreTaskChangeInput) (*UpdateTaskRunnersOutput, error) {
		scope := &ListTaskChangesInput{TaskPathInput: in.TaskPathInput, RunnerIDs: in.Body.RunnerIDs}
		_, ids, err := changeCopies(ctx, deps, scope, "tasks.manage.edit")
		if err != nil {
			return nil, err
		}
		copies, err := deps.Service.GetTaskChange(ctx, in.OrgID, in.ChangeID, ids)
		if err != nil {
			return nil, mapErr(err)
		}
		// A trigger the version had may start a task this user can't run.
		for _, c := range copies {
			if err := requireRunnableTargets(ctx, deps, in.OrgID, c.Change.TaskID, c.RestoreTriggers); err != nil {
				return nil, prefixRunner(c.RunnerID, err)
			}
		}
		restored, err := deps.Service.RestoreTaskChange(ctx, in.OrgID, in.TaskID, in.ChangeID, in.Body.RunnerIDs)
		if err != nil {
			return nil, mapErr(err)
		}
		out := &UpdateTaskRunnersOutput{}
		out.Body.Tasks = httpx.MapSlice(restored, toTaskWithChildrenDTO)
		return out, nil
	})
}

// changeCopies resolves the copies a history request is about: their task ids
// and each one's runner. A runner the request names must have a copy the
// caller holds perm on; without any, it is every copy they hold it on.
func changeCopies(ctx context.Context, deps Deps, in *ListTaskChangesInput, perm string) (runners map[string]string, ids []string, err error) {
	sess, ok := middleware.SessionFromContext(ctx)
	if !ok {
		return nil, nil, huma.Error401Unauthorized("You are not signed in.")
	}
	copies, err := deps.Service.GetTaskRunners(ctx, in.OrgID, in.TaskID)
	if err != nil {
		return nil, nil, mapErr(err)
	}
	runners = map[string]string{}
	named := map[string]bool{}
	for _, c := range copies {
		id, runnerID := c.Task.ID, c.Task.RunnerID
		asked := slices.Contains(in.RunnerIDs, runnerID)
		if len(in.RunnerIDs) > 0 && !asked {
			continue
		}
		if !middleware.Permitted(ctx, nil, nil, sess, perm, middleware.PathIDs(id, runnerID)) {
			if asked {
				return nil, nil, prefixRunner(runnerID, huma.Error403Forbidden("You don't have access to this task."))
			}
			continue
		}
		named[runnerID], runners[id] = true, runnerID
		ids = append(ids, id)
	}
	for _, runnerID := range in.RunnerIDs {
		if !named[runnerID] {
			return nil, nil, prefixRunner(runnerID, huma.Error404NotFound("Task not found."))
		}
	}
	return runners, ids, nil
}

// toTaskChangeDTOs folds changes, newest first and an entry per copy, into
// one per save. runners is each copy's runner.
func toTaskChangeDTOs(changes []domain.TaskChange, runners map[string]string) []TaskChangeDTO {
	out := []TaskChangeDTO{}
	add := func(list *[]string, names []string) {
		for _, name := range names {
			if !slices.Contains(*list, name) {
				*list = append(*list, name)
			}
		}
	}
	for _, c := range changes {
		if len(out) == 0 || out[len(out)-1].ID != c.ID {
			out = append(out, TaskChangeDTO{
				ID: c.ID, At: c.At, Action: string(c.Action), RestoredFrom: c.RestoredFrom,
				Fields: []string{}, SecretsSet: []string{}, SecretsRemoved: []string{}, RunnerIDs: []string{},
			})
		}
		dto := &out[len(out)-1]
		add(&dto.Fields, c.Fields)
		add(&dto.SecretsSet, c.SecretsSet)
		add(&dto.SecretsRemoved, c.SecretsRemoved)
		add(&dto.RunnerIDs, []string{runners[c.TaskID]})
	}
	for i := range out {
		slices.Sort(out[i].RunnerIDs)
	}
	return out
}

func toTaskChangeCopyDTO(c taskmgmt.ChangeOnCopy) TaskChangeCopyDTO {
	return TaskChangeCopyDTO{
		TaskID:         c.Change.TaskID,
		RunnerID:       c.RunnerID,
		Changed:        fieldChanges(c.Change.Fields, c.Before, c.After),
		Restore:        fieldChanges(c.RestoreFields, c.Now, c.Restored),
		MissingSecrets: ptr.OrEmpty(c.MissingSecrets),
		KeptSecrets:    ptr.OrEmpty(c.KeptSecrets),
		MaskedFields:   ptr.OrEmpty(c.MaskedFields),
		MissingTargets: ptr.OrEmpty(c.MissingTargets),
	}
}

// fieldChanges is fields' values in from and to. One that reads the same in
// both is left out: env counts as changed when only the task's secrets did.
func fieldChanges(fields []string, from, to taskmgmt.TaskWithChildren) []FieldChangeDTO {
	a, b := fieldValues(from), fieldValues(to)
	out := []FieldChangeDTO{}
	for _, f := range fields {
		was, _ := json.Marshal(a[f])
		is, _ := json.Marshal(b[f])
		if string(was) != string(is) {
			out = append(out, FieldChangeDTO{Field: f, From: a[f], To: b[f]})
		}
	}
	return out
}

// fieldValues is t's API fields by JSON name. It reads TaskDTO by its tags, so
// a new field needs nothing here.
func fieldValues(t taskmgmt.TaskWithChildren) map[string]any {
	dto := toTaskWithChildrenDTO(t)
	out := map[string]any{}
	v := reflect.ValueOf(dto.Task)
	for _, f := range reflect.VisibleFields(v.Type()) {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		out[name] = v.FieldByIndex(f.Index).Interface()
	}
	schedules := make([]ScheduleInputDTO, len(dto.Schedules))
	for i, s := range dto.Schedules {
		schedules[i] = ScheduleInputDTO{Cron: s.Cron, Timezone: s.Timezone, InputValues: s.InputValues, Enabled: &s.Enabled}
	}
	type trigger struct {
		TargetTaskID string `json:"targetTaskId"`
		TargetName   string `json:"targetName"`
		Condition    string `json:"condition"`
	}
	triggers := make([]trigger, len(dto.Triggers))
	for i, tr := range dto.Triggers {
		triggers[i] = trigger{tr.TargetTaskID, tr.TargetName, tr.Condition}
	}
	out["schedules"], out["triggers"] = schedules, triggers
	return out
}
