package taskshandlers

import (
	"cmp"
	"context"
	"net/http"
	"slices"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/domain"
	runshandlers "github.com/runwisp/station-backend/internal/services/api/handlers/runs"
)

// This file holds the read-only task endpoints (execution history and the
// in-memory service status). A task's schedules and triggers come with the
// task itself (tasks-get). The write-path
// (create/update/delete) lives in register.go; service control in
// register_service.go. All share the Deps and mapErr defined in register.go.

func registerListRuns(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "tasks-list-runs",
		Method:      http.MethodGet,
		Path:        "/api/v1/orgs/{orgId}/tasks/{taskId}/runs",
		Summary:     "List task runs",
		Tags:        []string{"tasks"},
		Metadata: map[string]any{
			middleware.MetaPermissions: []string{"tasks.read"},
		},
	}, func(ctx context.Context, in *ListTaskRunsInput) (*ListTaskRunsOutput, error) {
		liveness := runshandlers.NewRunnerLivenessResolver(deps.Registry, in.OrgID, deps.Logger)
		out := &ListTaskRunsOutput{}
		if in.Around != "" {
			return out, runsAround(ctx, deps, in, liveness, out)
		}
		filter, err := runshandlers.BuildRunFilter(in.RunListParams, in.Deleted)
		if err != nil {
			return nil, err
		}
		execs, more, total, err := deps.Service.ListExecutionsByTask(ctx, in.OrgID, in.TaskID, filter)
		if err != nil {
			return nil, mapErr(err)
		}
		out.Body.RunListPage = runshandlers.ToRunListPage(ctx, in.RunListParams, execs, more, total, liveness)
		return out, nil
	})
}

// runsAround answers the runs around in.Around, newest first: two seeks from
// it on idx_executions_task, so a run deep in the history costs what the
// newest does.
func runsAround(ctx context.Context, deps Deps, in *ListTaskRunsInput, liveness *runshandlers.RunnerLivenessResolver, out *ListTaskRunsOutput) error {
	run, err := deps.Service.GetExecution(ctx, in.OrgID, in.TaskID, in.Around)
	if err != nil {
		return mapErr(err)
	}
	half := max(in.Limit/2, 1)
	key := run.ListKey()
	newer, _, _, err := deps.Service.ListExecutionsByTask(ctx, in.OrgID, in.TaskID,
		domain.ExecutionListFilter{Asc: true, After: &key, Limit: half})
	if err != nil {
		return mapErr(err)
	}
	older, moreOlder, _, err := deps.Service.ListExecutionsByTask(ctx, in.OrgID, in.TaskID,
		domain.ExecutionListFilter{After: &key, Limit: half})
	if err != nil {
		return mapErr(err)
	}
	slices.Reverse(newer)
	window := append(append(newer, run), older...)
	out.Body.Executions = make([]runshandlers.RunDTO, len(window))
	for i, e := range window {
		out.Body.Executions[i] = runshandlers.ToRunDTO(e, liveness.Resolve(ctx, e))
	}
	out.Body.ReachesFirst = !moreOlder
	return nil
}

func registerGetRun(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "tasks-get-run",
		Method:      http.MethodGet,
		Path:        "/api/v1/orgs/{orgId}/tasks/{taskId}/runs/{runId}",
		Summary:     "Get a single task run",
		Tags:        []string{"tasks"},
		Metadata: map[string]any{
			middleware.MetaPermissions: []string{"tasks.read"},
		},
	}, func(ctx context.Context, in *GetTaskRunInput) (*GetTaskRunOutput, error) {
		exec, err := deps.Service.GetExecution(ctx, in.OrgID, in.TaskID, in.ExecutionID)
		if err != nil {
			return nil, mapErr(err)
		}
		out := &GetTaskRunOutput{}
		liveness := runshandlers.NewRunnerLivenessResolver(deps.Registry, in.OrgID, deps.Logger)
		out.Body.Execution = runshandlers.ToRunDTO(exec, liveness.Resolve(ctx, exec))
		runshandlers.NameActors(ctx, deps.Users, &out.Body.Execution)
		return out, nil
	})
}

func registerGetServiceStatus(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "tasks-get-service-status",
		Method:      http.MethodGet,
		Path:        "/api/v1/orgs/{orgId}/tasks/{taskId}/service/status",
		Summary:     "Get a service's latest supervisor status",
		Description: "Latest per-instance state, restart counts, and rollup health the daemon reported for an always-on service, straight from the in-memory live registry, never the durable DB. available=false means no snapshot is on hand: the runner is offline (the snapshot expired with its connection) or the service has never reported. 400 if the task is not a service.",
		Tags:        []string{"tasks"},
		Metadata: map[string]any{
			middleware.MetaPermissions: []string{"tasks.read"},
		},
	}, func(ctx context.Context, in *TaskPathInput) (*GetServiceStatusOutput, error) {
		st, ok, err := deps.Service.GetServiceStatus(ctx, in.OrgID, in.TaskID)
		if err != nil {
			return nil, mapErr(err)
		}
		out := &GetServiceStatusOutput{}
		out.Body.Available = ok
		if ok {
			dto := toServiceStatusDTO(st)
			out.Body.Status = &dto
		}
		return out, nil
	})
}

func registerListUpcoming(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "tasks-list-upcoming",
		Method:      http.MethodGet,
		Path:        "/api/v1/orgs/{orgId}/tasks/upcoming",
		Summary:     "List upcoming scheduled runs",
		Description: "The soonest scheduled fires of enabled tasks, soonest first. A task with several schedules may appear once per schedule.",
		Tags:        []string{"tasks"},
		Metadata: map[string]any{
			middleware.MetaPermissions: []string{"tasks.read"},
			middleware.MetaScopedList:  true,
		},
	}, func(ctx context.Context, in *ListUpcomingInput) (*ListUpcomingOutput, error) {
		runs, err := deps.Service.ListUpcoming(ctx, in.OrgID, middleware.TaskScopeFrom(ctx), in.Limit)
		if err != nil {
			return nil, mapErr(err)
		}
		out := &ListUpcomingOutput{}
		out.Body.Upcoming = make([]UpcomingRunDTO, len(runs))
		for i, u := range runs {
			out.Body.Upcoming[i] = UpcomingRunDTO{TaskID: u.TaskID, RunnerID: u.RunnerID, Name: u.Name, DisplayName: cmp.Or(u.DisplayName, u.Name), At: u.At}
		}
		return out, nil
	})
}
