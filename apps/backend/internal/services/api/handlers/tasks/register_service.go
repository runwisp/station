package taskshandlers

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/rbac"
	runnershandlers "github.com/runwisp/station-backend/internal/services/api/handlers/runners"
)

// serviceActionPerms is the permission each service control action needs.
// The action enum makes huma refuse any other action before the handler.
var serviceActionPerms = map[string]string{
	"start":   "tasks.run.start",
	"stop":    "tasks.run.stop",
	"restart": "tasks.run.restart",
}

func registerControlService(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "tasks-control-service",
		Method:      http.MethodPost,
		Path:        "/api/v1/orgs/{orgId}/tasks/{taskId}/service/control",
		Summary:     "Start, stop, or restart a service",
		Description: "Records the service's desired state and sends the action (start | stop | restart) to every connected daemon of its runner, returning each one's answer. delivered=false with no results means the runner was offline; the desired state still applies when it reconnects. 400 if the task is not a service. Needs tasks.run.start, tasks.run.stop or tasks.run.restart, by action.",
		Tags:        []string{"tasks"},
		// The permission depends on the action, so the handler checks it.
	}, func(ctx context.Context, in *ControlServiceInput) (*ControlServiceOutput, error) {
		perm, ok := serviceActionPerms[in.Body.Action]
		if !ok {
			// Unreachable while the enum and this map agree; an action added
			// to one only is refused, never run unchecked.
			return nil, huma.Error422UnprocessableEntity("Unknown service action: " + in.Body.Action)
		}
		sess, _ := middleware.SessionFromContext(ctx)
		param := func(name string) string {
			if name == "taskId" {
				return in.TaskID
			}
			return ""
		}
		if !middleware.Permitted(ctx, deps.Service, nil, sess, perm, param) {
			return nil, huma.Error403Forbidden("You don't have permission to do this. It needs: " + rbac.PermissionLabel(perm))
		}
		cmd, err := deps.Service.ControlService(ctx, in.OrgID, in.TaskID, in.Body.Action)
		if err != nil {
			return nil, mapErr(err)
		}
		out := &ControlServiceOutput{Body: runnershandlers.DaemonResults{Results: []runnershandlers.DaemonResultDTO{}}}
		if deps.Requester == nil || cmd.RunnerID == "" {
			return out, nil
		}
		out.Body, err = runnershandlers.AskDaemons(ctx, deps.Requester, msg.TopicReqServiceControl, cmd)
		return out, err
	})
}

func registerClearOverrides(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "tasks-clear-overrides",
		Method:      http.MethodPost,
		Path:        "/api/v1/orgs/{orgId}/tasks/{taskId}/clear-overrides",
		Summary:     "Revert sticky field overrides on a synced task",
		Description: "Drops the per-field override markers an operator set on a TOML-synced task so the daemon's config value re-overlays on the next sync. An empty fields list reverts everything. The field values don't change until that sync lands. 404 if the task is missing.",
		Tags:        []string{"tasks"},
		Metadata: map[string]any{
			middleware.MetaPermissions: []string{"tasks.manage.edit"},
		},
	}, func(ctx context.Context, in *ClearOverridesInput) (*ClearOverridesOutput, error) {
		out, err := deps.Service.ClearTaskOverrides(ctx, in.OrgID, in.TaskID, in.Body.Fields)
		if err != nil {
			return nil, mapErr(err)
		}
		resp := &ClearOverridesOutput{}
		resp.Body.Task = toTaskWithChildrenDTO(out)
		return resp, nil
	})
}
