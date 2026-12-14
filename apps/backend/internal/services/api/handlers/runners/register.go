package runnershandlers

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/pagecursor"
	runshandlers "github.com/runwisp/station-backend/internal/services/api/handlers/runs"
	"github.com/runwisp/station-backend/internal/services/api/runnermgmt"
)

// Deps is the bundle of collaborators every handler in this package needs.
type Deps struct {
	Service *runnermgmt.Service
	// Registry resolves whether a pending execution's runner is live right now
	// so the execution DTO can carry runnerOnline (offline-wait vs queued).
	// Read-only live-registry lookup, cached per runner per response; nil is safe.
	Registry core.LiveConnectionLister
	// Requester asks Hub to send agent:restart / agent:upgrade to the runner's
	// daemons and waits for their results. nil answers 503 (gen-openapi).
	Requester core.Requester
	Logger    *slog.Logger
}

// Register mounts every /api/v1/orgs/{orgId}/runners operation on api.
func Register(api huma.API, deps Deps) {
	registerList(api, deps)
	registerCreate(api, deps)
	registerGet(api, deps)
	registerUpdate(api, deps)
	registerDelete(api, deps)
	registerRestart(api, deps)
	registerUpgrade(api, deps)
	registerListConnections(api, deps)
	registerListLiveConnections(api, deps)
	registerGetSystemStats(api, deps)
	registerListRuns(api, deps)
}

func registerList(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "runners-list",
		Method:      http.MethodGet,
		Path:        "/api/v1/orgs/{orgId}/runners",
		Summary:     "List runners",
		Tags:        []string{"runners"},
		Metadata: map[string]any{
			middleware.MetaPermissions: []string{"runners.read"},
		},
	}, func(ctx context.Context, in *ListRunnersInput) (*ListRunnersOutput, error) {
		f := domain.RunnerListFilter{Q: in.Q, Status: in.Status, Limit: in.Limit}
		if err := pagecursor.Decode(in.After, runnerListSort, &f.After); err != nil {
			return nil, huma.Error400BadRequest("invalid cursor")
		}
		runners, more, total, err := deps.Service.ListRunners(ctx, in.OrgID, f)
		if err != nil {
			return nil, mapErr(err)
		}
		ids := make([]string, len(runners))
		for i, r := range runners {
			ids[i] = r.ID
		}
		stats, err := deps.Service.NewestSystemStats(ctx, in.OrgID, ids)
		if err != nil {
			return nil, mapErr(err)
		}
		out := &ListRunnersOutput{}
		out.Body.Runners = make([]RunnerListItemDTO, len(runners))
		for i, r := range runners {
			item := RunnerListItemDTO{RunnerDTO: toRunnerDTO(r), TaskCount: r.TaskCount, QueuedRuns: r.QueuedCount}
			if st, ok := stats[r.ID]; ok {
				dto := toSystemStatsDTO(st)
				item.System = &dto
			}
			conns, err := deps.Service.ListLiveConnections(ctx, in.OrgID, r.ID)
			if err != nil {
				return nil, mapErr(err)
			}
			item.setLive(conns)
			out.Body.Runners[i] = item
		}
		if more {
			out.Body.NextCursor = pagecursor.Encode(runnerListSort, runners[len(runners)-1].ID)
		}
		if total != nil {
			out.Body.SetTotal(*total)
		}
		return out, nil
	})
}

// connectionListSort names the connection list's order in its cursors.
const connectionListSort = "connected.desc"

// runnerListSort names the runner list's one order in its cursors.
const runnerListSort = "id"

func registerCreate(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "runners-create",
		Method:      http.MethodPost,
		Path:        "/api/v1/orgs/{orgId}/runners",
		Summary:     "Create runner",
		Tags:        []string{"runners"},
		Metadata: map[string]any{
			middleware.MetaPermissions: []string{"runners.manage.create"},
		},
	}, func(ctx context.Context, in *CreateRunnerInput) (*CreateRunnerOutput, error) {
		input := runnermgmt.CreateRunnerInput{
			ID:               in.Body.ID,
			ConcurrencyLimit: in.Body.ConcurrencyLimit,
			Enabled:          in.Body.Enabled,
		}
		r, err := deps.Service.CreateRunner(ctx, in.OrgID, input)
		if err != nil {
			return nil, mapErr(err)
		}
		out := &CreateRunnerOutput{}
		out.Body.Runner = toRunnerDTO(r)
		return out, nil
	})
}

func registerGet(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "runners-get",
		Method:      http.MethodGet,
		Path:        "/api/v1/orgs/{orgId}/runners/{runnerId}",
		Summary:     "Get runner",
		Tags:        []string{"runners"},
		Metadata: map[string]any{
			middleware.MetaPermissions: []string{"runners.read"},
		},
	}, func(ctx context.Context, in *RunnerPathInput) (*GetRunnerOutput, error) {
		r, err := deps.Service.GetRunner(ctx, in.OrgID, in.RunnerID)
		if err != nil {
			return nil, mapErr(err)
		}
		counts, err := deps.Service.TaskCounts(ctx, in.OrgID, in.RunnerID)
		if err != nil {
			return nil, mapErr(err)
		}
		out := &GetRunnerOutput{}
		out.Body.Runner = toRunnerDTO(r)
		out.Body.Runner.Env = r.Env
		out.Body.Runner.Secrets = SecretDTOs(r.Secrets, nil)
		out.Body.Tasks = RunnerTasksDTO(counts)
		return out, nil
	})
}

func registerUpdate(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "runners-update",
		Method:      http.MethodPatch,
		Path:        "/api/v1/orgs/{orgId}/runners/{runnerId}",
		Summary:     "Update runner",
		Tags:        []string{"runners"},
		Metadata: map[string]any{
			middleware.MetaPermissions: []string{"runners.manage.edit"},
		},
	}, func(ctx context.Context, in *UpdateRunnerInput) (*UpdateRunnerOutput, error) {
		patch := runnermgmt.UpdateRunnerInput{
			Enabled:               in.Body.Enabled,
			ConcurrencyLimit:      in.Body.ConcurrencyLimit,
			ClearConcurrencyLimit: slices.Contains(in.Body.Clear, "concurrencyLimit"),
			Env:                   in.Body.Env,
			Secrets:               SecretPatch(in.Body.Secrets),
		}
		// The variables reach every Station task's runs on the runner, so
		// they are a task edit there too.
		if in.Body.Env != nil || in.Body.Secrets != nil {
			sess, ok := middleware.SessionFromContext(ctx)
			param := func(name string) string {
				if name == "runnerId" {
					return in.RunnerID
				}
				return ""
			}
			if !ok || !middleware.Permitted(ctx, nil, nil, sess, "tasks.manage.edit", param) {
				return nil, huma.Error403Forbidden("Setting a runner's variables also needs permission to edit its tasks.")
			}
		}
		r, err := deps.Service.UpdateRunner(ctx, in.OrgID, in.RunnerID, patch)
		if err != nil {
			return nil, mapErr(err)
		}
		out := &UpdateRunnerOutput{}
		out.Body.Runner = toRunnerDTO(r)
		out.Body.Runner.Env = r.Env
		out.Body.Runner.Secrets = SecretDTOs(r.Secrets, nil)
		return out, nil
	})
}

func registerDelete(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID:   "runners-delete",
		Method:        http.MethodDelete,
		Path:          "/api/v1/orgs/{orgId}/runners/{runnerId}",
		Summary:       "Delete runner",
		Tags:          []string{"runners"},
		DefaultStatus: http.StatusNoContent,
		Metadata: map[string]any{
			middleware.MetaPermissions: []string{"runners.manage.delete"},
		},
	}, func(ctx context.Context, in *DeleteRunnerInput) (*DeleteRunnerOutput, error) {
		if err := deps.Service.DeleteRunner(ctx, in.OrgID, in.RunnerID); err != nil {
			return nil, mapErr(err)
		}
		return &DeleteRunnerOutput{}, nil
	})
}

func registerListConnections(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "runners-list-connections",
		Method:      http.MethodGet,
		Path:        "/api/v1/orgs/{orgId}/runners/{runnerId}/connections",
		Summary:     "List runner connection audit rows",
		Tags:        []string{"runners"},
		Metadata: map[string]any{
			middleware.MetaPermissions: []string{"runners.read"},
		},
	}, func(ctx context.Context, in *ListConnectionsInput) (*ListConnectionsOutput, error) {
		var after *domain.RunnerPageKey
		if in.After != "" {
			at, id, err := pagecursor.DecodeAt(in.After, connectionListSort)
			if err != nil {
				return nil, huma.Error400BadRequest("invalid cursor")
			}
			after = &domain.RunnerPageKey{At: at, ID: id}
		}
		conns, more, total, err := deps.Service.ListConnections(ctx, in.OrgID, in.RunnerID, in.Open, after, in.Limit)
		if err != nil {
			return nil, mapErr(err)
		}
		out := &ListConnectionsOutput{}
		out.Body.Connections = make([]RunnerConnectionDTO, len(conns))
		for i, c := range conns {
			out.Body.Connections[i] = toRunnerConnectionDTO(c)
		}
		if more {
			last := conns[len(conns)-1]
			out.Body.NextCursor = pagecursor.EncodeAt(connectionListSort, last.ConnectedAt, last.ID)
		}
		if total != nil {
			out.Body.SetTotal(*total)
		}
		return out, nil
	})
}

func registerListLiveConnections(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "runners-list-live-connections",
		Method:      http.MethodGet,
		Path:        "/api/v1/orgs/{orgId}/runners/{runnerId}/connections/live",
		Summary:     "List a runner's currently-open WS connections",
		Description: "Live connection state straight from the in-memory live registry, never the durable audit. Empty when the runner has no open sockets. lastHeartbeat is the freshness anchor for 'Connected' / 'last seen Xs ago'.",
		Tags:        []string{"runners"},
		Metadata: map[string]any{
			middleware.MetaPermissions: []string{"runners.read"},
		},
	}, func(ctx context.Context, in *RunnerPathInput) (*ListLiveConnectionsOutput, error) {
		conns, err := deps.Service.ListLiveConnections(ctx, in.OrgID, in.RunnerID)
		if err != nil {
			return nil, mapErr(err)
		}
		out := &ListLiveConnectionsOutput{}
		out.Body.Connections = make([]LiveConnectionDTO, len(conns))
		for i, c := range conns {
			out.Body.Connections[i] = toLiveConnectionDTO(c)
		}
		return out, nil
	})
}

func registerGetSystemStats(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "runners-get-system-stats",
		Method:      http.MethodGet,
		Path:        "/api/v1/orgs/{orgId}/runners/{runnerId}/system",
		Summary:     "Get a runner's latest system metrics",
		Description: "Latest live host snapshot (CPU, memory, uptime, identity) each of the runner's connected daemons piggybacked on its heartbeat, newest connection first, straight from the in-memory live registry, never the durable DB. An empty list means no snapshot is on hand: the runner is offline (snapshots go with their connection) or its daemons report none.",
		Tags:        []string{"runners"},
		Metadata: map[string]any{
			middleware.MetaPermissions: []string{"runners.read"},
		},
	}, func(ctx context.Context, in *RunnerPathInput) (*GetSystemStatsOutput, error) {
		stats, err := deps.Service.ListSystemStats(ctx, in.OrgID, in.RunnerID)
		if err != nil {
			return nil, mapErr(err)
		}
		out := &GetSystemStatsOutput{}
		out.Body.Daemons = make([]SystemStatsDTO, len(stats))
		for i, st := range stats {
			out.Body.Daemons[i] = toSystemStatsDTO(st)
		}
		return out, nil
	})
}

func registerListRuns(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "runners-list-runs",
		Method:      http.MethodGet,
		Path:        "/api/v1/orgs/{orgId}/runners/{runnerId}/runs",
		Summary:     "List a runner's runs",
		Tags:        []string{"runners"},
		Metadata: map[string]any{
			middleware.MetaPermissions: []string{"tasks.read"},
		},
	}, func(ctx context.Context, in *ListRunsInput) (*ListRunsOutput, error) {
		filter, err := runshandlers.BuildRunFilter(in.RunListParams, false)
		if err != nil {
			return nil, err
		}
		execs, more, total, err := deps.Service.ListExecutionsByRunner(ctx, in.OrgID, in.RunnerID, filter)
		if err != nil {
			return nil, mapErr(err)
		}
		liveness := runshandlers.NewRunnerLivenessResolver(deps.Registry, in.OrgID, deps.Logger)
		out := &ListRunsOutput{Body: runshandlers.ToRunListPage(ctx, in.RunListParams, execs, more, total, liveness)}
		return out, nil
	})
}

func mapErr(err error) error {
	switch {
	case errors.Is(err, runnermgmt.ErrRunnerNotFound):
		return huma.Error404NotFound("Runner not found.")
	case errors.Is(err, runnermgmt.ErrRunnerAlreadyExists):
		return huma.Error409Conflict("A runner with this ID already exists.")
	case errors.Is(err, runnermgmt.ErrInvalidEnv):
		return huma.Error400BadRequest(err.Error())
	case errors.Is(err, runnermgmt.ErrRunnerLimit):
		return huma.Error403Forbidden("This organization already has as many runners as it may.")
	default:
		return err
	}
}
