package taskshandlers

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/services/api/taskmgmt"
)

// GetTaskRunnersOutput is one task on every runner the caller may read it on.
type GetTaskRunnersOutput struct {
	Body struct {
		Tasks   []TaskWithChildrenDTO `json:"tasks" doc:"the task's copies: the one asked for first, then the others by runner"`
		Differs []string              `json:"differs" doc:"fields whose value is not the same on every listed copy, keyed like the task's JSON fields"`
	}
}

// UpdateTaskRunnersInput is one edit to a task's copies on several runners.
type UpdateTaskRunnersInput struct {
	OrgID  string `path:"orgId"`
	TaskID string `path:"taskId"`
	Body   struct {
		RunnerIDs []string `json:"runnerIds" minItems:"1" maxItems:"200" doc:"the runners whose copy of the task the edit applies to"`
		UpdateTaskBody
	}
}

// UpdateTaskRunnersOutput is the edited copies, in runnerIds order.
type UpdateTaskRunnersOutput struct {
	Body struct {
		Tasks []TaskWithChildrenDTO `json:"tasks"`
	}
}

func registerUpdateRunners(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "tasks-update-runners",
		Method:      http.MethodPatch,
		Path:        "/api/v1/orgs/{orgId}/tasks/{taskId}/runners",
		Summary:     "Update task on several runners",
		Description: "Applies one edit to the task's copy on each of runnerIds, all or nothing: a runner that refuses rolls back every copy " +
			"and the error names it. Omitted fields stay as they are on each copy, and a runwisp.toml copy keeps the edit as overrides. " +
			"A trigger target on taskId's runner stands for the task of the same name on each runner.",
		Tags: []string{"tasks"},
		Metadata: map[string]any{
			middleware.MetaPermissions: []string{"tasks.manage.edit"},
		},
	}, func(ctx context.Context, in *UpdateTaskRunnersInput) (*UpdateTaskRunnersOutput, error) {
		sess, ok := middleware.SessionFromContext(ctx)
		if !ok {
			return nil, huma.Error401Unauthorized("You are not signed in.")
		}
		copies, err := deps.Service.GetTaskRunners(ctx, in.OrgID, in.TaskID)
		if err != nil {
			return nil, mapErr(err)
		}
		byRunner := map[string]string{}
		for _, c := range copies {
			byRunner[c.Task.RunnerID] = c.Task.ID
		}
		// The route checked taskId; every other copy needs its own grant.
		for _, runnerID := range in.Body.RunnerIDs {
			taskID, ok := byRunner[runnerID]
			if !ok {
				return nil, prefixRunner(runnerID, huma.Error404NotFound("Task not found."))
			}
			if !middleware.Permitted(ctx, nil, nil, sess, "tasks.manage.edit", copyParam(taskID, runnerID)) {
				return nil, huma.Error403Forbidden("You can't edit this task on runner " + runnerID + ".")
			}
		}
		patch := in.Body.toPatch()
		var triggers map[string][]taskmgmt.TriggerInput
		if patch.Triggers != nil {
			if triggers, err = deps.Service.ResolveTriggersOnRunners(ctx, in.OrgID, in.TaskID, in.Body.RunnerIDs, *patch.Triggers); err != nil {
				return nil, mapErr(err)
			}
			for _, runnerID := range in.Body.RunnerIDs {
				list := triggers[runnerID]
				if err := requireRunnableTargets(ctx, deps, in.OrgID, byRunner[runnerID], &list); err != nil {
					return nil, prefixRunner(runnerID, err)
				}
			}
		}
		updated, err := deps.Service.UpdateTaskOnRunners(ctx, in.OrgID, in.TaskID, in.Body.RunnerIDs, patch, triggers)
		if err != nil {
			return nil, mapErr(err)
		}
		out := &UpdateTaskRunnersOutput{}
		out.Body.Tasks = make([]TaskWithChildrenDTO, len(updated))
		for i, c := range updated {
			out.Body.Tasks[i] = toTaskWithChildrenDTO(c)
		}
		return out, nil
	})
}

// copyParam resolves a permission's path params for one copy of a task.
func copyParam(taskID, runnerID string) func(string) string {
	return func(name string) string {
		switch name {
		case "taskId":
			return taskID
		case "runnerId":
			return runnerID
		}
		return ""
	}
}

func registerGetRunners(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "tasks-get-runners",
		Method:      http.MethodGet,
		Path:        "/api/v1/orgs/{orgId}/tasks/{taskId}/runners",
		Summary:     "Get task on all its runners",
		Description: "The task on every runner it is on: a name on several runners is one task, each runner holding its own copy. " +
			"Copies the caller can't read are left out. A trashed task lists only itself.",
		Tags: []string{"tasks"},
		Metadata: map[string]any{
			middleware.MetaPermissions: []string{"tasks.read"},
		},
	}, func(ctx context.Context, in *TaskPathInput) (*GetTaskRunnersOutput, error) {
		sess, ok := middleware.SessionFromContext(ctx)
		if !ok {
			return nil, huma.Error401Unauthorized("You are not signed in.")
		}
		copies, err := deps.Service.GetTaskRunners(ctx, in.OrgID, in.TaskID)
		if err != nil {
			return nil, mapErr(err)
		}
		// The anchor passed the route's check; the others need their own,
		// as grants can be per task or per runner.
		readable := copies[:1]
		for _, c := range copies[1:] {
			if middleware.Permitted(ctx, nil, nil, sess, "tasks.read", copyParam(c.Task.ID, c.Task.RunnerID)) {
				readable = append(readable, c)
			}
		}
		out := &GetTaskRunnersOutput{}
		out.Body.Tasks = make([]TaskWithChildrenDTO, len(readable))
		for i, c := range readable {
			out.Body.Tasks[i] = toTaskWithChildrenDTO(c)
		}
		out.Body.Differs = taskmgmt.Differs(readable)
		return out, nil
	})
}
