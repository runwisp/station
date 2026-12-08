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
			param := func(name string) string {
				switch name {
				case "taskId":
					return c.Task.ID
				case "runnerId":
					return c.Task.RunnerID
				}
				return ""
			}
			if middleware.Permitted(ctx, nil, nil, sess, "tasks.read", param) {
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
