package taskshandlers

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/httpx"
	"github.com/runwisp/station-backend/internal/platform/pagecursor"
	runshandlers "github.com/runwisp/station-backend/internal/services/api/handlers/runs"
	"github.com/runwisp/station-backend/internal/services/api/taskmgmt"
)

// Deps is the bundle of collaborators every handler in this package needs.
type Deps struct {
	Service *taskmgmt.Service
	// Registry resolves whether a pending execution's runner is live right now
	// so the execution DTO can carry runnerOnline (offline-wait vs queued).
	// Read-only live-registry lookup, cached per runner per response; nil is safe.
	Registry core.LiveConnectionLister
	// Requester asks Hub to send service:control to the runner's daemons and
	// waits for their results. nil reports the action as not delivered.
	Requester core.Requester
	Logger    *slog.Logger
	// LogStorageDefault is the deployment's log storage mode, reported next
	// to the org setting that falls back to it.
	LogStorageDefault domain.LogStorage
	// RetentionRunsDefault and AuditRetentionDefault are the station-wide
	// retention defaults, reported next to the org overrides.
	RetentionRunsDefault  int
	AuditRetentionDefault time.Duration
	// Users names who ran or stopped an execution; nil leaves the names out.
	Users core.UserNamer
}

// Register mounts every /api/v1/orgs/{orgId}/tasks operation on api.
func Register(api huma.API, deps Deps) {
	registerList(api, deps)
	registerCreate(api, deps)
	registerGet(api, deps)
	registerUpdate(api, deps)
	registerDelete(api, deps)
	registerListRuns(api, deps)
	registerListUpcoming(api, deps)
	registerGetRun(api, deps)
	registerGetServiceStatus(api, deps)
	registerControlService(api, deps)
	registerOrgLogStorage(api, deps)
	registerOrgRetention(api, deps)
	registerClearOverrides(api, deps)
}

func registerList(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "tasks-list",
		Method:      http.MethodGet,
		Path:        "/api/v1/orgs/{orgId}/tasks",
		Summary:     "List tasks",
		Description: "One page of the org's tasks, as the task list shows them; get one task for its script, env and settings.",
		Tags:        []string{"tasks"},
		Metadata: map[string]any{
			middleware.MetaPermissions: []string{"tasks.read"},
			middleware.MetaScopedList:  true,
		},
	}, func(ctx context.Context, in *ListTasksInput) (*ListTasksOutput, error) {
		if in.Sort == domain.TaskSortFailing {
			if in.RunnerID == "" {
				return nil, huma.Error400BadRequest("sort=failing lists one runner's tasks: set runnerId.")
			}
			in.Dir = "asc"
		}
		sort := in.Sort + "." + in.Dir
		f := domain.TaskListFilter{
			Sort: in.Sort, Desc: in.Dir == "desc", Q: in.Q, RunnerID: in.RunnerID, Group: in.Group,
			Status: in.Status, Deleted: in.Deleted, Scope: middleware.TaskScopeFrom(ctx), Limit: in.Limit,
		}
		if in.After != "" {
			var k domain.TaskListKey
			var err error
			switch in.Sort {
			case domain.TaskSortName:
				err = pagecursor.Decode(in.After, sort, &k.Name, &k.ID)
			case domain.TaskSortFailing:
				err = pagecursor.Decode(in.After, sort, &k.Failing, &k.Name, &k.ID)
			default:
				err = pagecursor.Decode(in.After, sort, &k.Ungrouped, &k.Group, &k.Name, &k.ID)
			}
			if err != nil {
				return nil, huma.Error400BadRequest("after is not a cursor of this list and sort.")
			}
			f.After = &k
		}
		page, err := deps.Service.ListTaskPage(ctx, in.OrgID, f)
		if err != nil {
			return nil, mapErr(err)
		}
		out := &ListTasksOutput{}
		out.Body.Tasks = make([]TaskListItemDTO, len(page.Tasks))
		liveness := runshandlers.NewRunnerLivenessResolver(deps.Registry, in.OrgID, deps.Logger)
		for i, t := range page.Tasks {
			var nr *domain.TaskNextRun
			var lr *domain.TaskLatestRun
			if v, ok := page.NextRun[t.ID]; ok {
				nr = &v
			}
			if v, ok := page.LastRun[t.ID]; ok {
				lr = &v
			}
			out.Body.Tasks[i] = toTaskListItemDTO(t, nr, lr)
			out.Body.Tasks[i].RunnerOnline = liveness.Online(ctx, t.RunnerID)
			// In-memory read; a failure only leaves the live state out.
			if st, ok, err := deps.Service.ServiceStatusOf(ctx, in.OrgID, t); err == nil && ok {
				dto := toServiceStatusDTO(st)
				out.Body.Tasks[i].ServiceStatus = &dto
			}
		}
		if page.Total != nil {
			out.Body.SetTotal(*page.Total)
		}
		if page.More {
			last := page.Tasks[len(page.Tasks)-1]
			k := last.ListKey()
			switch in.Sort {
			case domain.TaskSortName:
				out.Body.NextCursor = pagecursor.Encode(sort, k.Name, k.ID)
			case domain.TaskSortFailing:
				// The page's own newest run, read just after the page: a run
				// ending in between shifts at most this task across the split.
				lr, ok := page.LastRun[last.ID]
				out.Body.NextCursor = pagecursor.Encode(sort, ok && lr.Status.Failed(), k.Name, k.ID)
			default:
				out.Body.NextCursor = pagecursor.Encode(sort, k.Ungrouped, k.Group, k.Name, k.ID)
			}
		}
		return out, nil
	})
}

func registerCreate(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "tasks-create",
		Method:      http.MethodPost,
		Path:        "/api/v1/orgs/{orgId}/tasks",
		Summary:     "Create task",
		Tags:        []string{"tasks"},
		Metadata: map[string]any{
			middleware.MetaPermissions: []string{"tasks.manage.create"},
		},
	}, func(ctx context.Context, in *CreateTaskInput) (*CreateTaskOutput, error) {
		body := in.Body
		input := taskmgmt.CreateTaskInput{
			RunnerID:            body.RunnerID,
			Name:                body.Name,
			Group:               body.Group,
			Description:         body.Description,
			Distribution:        domain.Distribution(body.Distribution),
			ConcurrencyLimit:    body.ConcurrencyLimit,
			ConcurrencyBehavior: domain.ConcurrencyBehavior(body.ConcurrencyBehavior),
			MaxQueueSize:        body.MaxQueueSize,
			RestartPolicy:       domain.RestartPolicy(body.RestartPolicy),
			RetryDelay:          body.RetryDelay,
			MaxRetries:          body.MaxRetries,
			Timeout:             body.Timeout,
			Env:                 body.Env,
			GracefulStop:        body.GracefulStop,
			LogMaxSize:          body.LogMaxSize,
			LogOnFull:           body.LogOnFull,
			LogStorage:          domain.LogStorageFromAPI(body.LogStorage),
			Failures:            body.Failures,
			CatchUp:             domain.MissedRunPolicy(body.CatchUp),
			MaxCatchUpRuns:      body.MaxCatchUpRuns,
			Jitter:              body.Jitter,
			Kind:                domain.TaskKind(body.Kind),
			Instances:           body.Instances,
			RestartDelay:        body.RestartDelay,
			BackoffResetAfter:   body.BackoffResetAfter,
			Priority:            body.Priority,
			Script:              body.Script,
			InputDefinition:     body.InputDefinition,
			InputValues:         body.InputValues,
			Enabled:             body.Enabled,
			RetentionRuns:       body.RetentionRuns,
			RetentionInterval:   msToDuration(body.RetentionInterval),
			Schedules:           toScheduleInputs(body.Schedules),
			Triggers:            toTriggerInputs(body.Triggers),
		}
		if body.Autostart != nil {
			input.Autostart = *body.Autostart
		}
		if body.RetryBackoff != nil {
			rb := domain.RetryBackoff(*body.RetryBackoff)
			input.RetryBackoff = &rb
		}
		if body.RestartBackoff != nil {
			sb := domain.ServiceRestartBackoff(*body.RestartBackoff)
			input.RestartBackoff = &sb
		}
		if err := requireRunnableTargets(ctx, deps, in.OrgID, "", input.Triggers); err != nil {
			return nil, err
		}
		out, err := deps.Service.CreateTask(ctx, in.OrgID, input)
		if err != nil {
			return nil, mapErr(err)
		}
		resp := &CreateTaskOutput{}
		resp.Body.Task = toTaskWithChildrenDTO(out)
		return resp, nil
	})
}

func registerGet(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "tasks-get",
		Method:      http.MethodGet,
		Path:        "/api/v1/orgs/{orgId}/tasks/{taskId}",
		Summary:     "Get task",
		Tags:        []string{"tasks"},
		Metadata: map[string]any{
			middleware.MetaPermissions: []string{"tasks.read"},
		},
	}, func(ctx context.Context, in *TaskPathInput) (*GetTaskOutput, error) {
		out, err := deps.Service.GetTask(ctx, in.OrgID, in.TaskID)
		if err != nil {
			return nil, mapErr(err)
		}
		resp := &GetTaskOutput{}
		resp.Body.Task = toTaskWithChildrenDTO(out)
		return resp, nil
	})
}

func registerUpdate(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "tasks-update",
		Method:      http.MethodPatch,
		Path:        "/api/v1/orgs/{orgId}/tasks/{taskId}",
		Summary:     "Update task",
		Tags:        []string{"tasks"},
		Metadata: map[string]any{
			middleware.MetaPermissions: []string{"tasks.manage.edit"},
		},
	}, func(ctx context.Context, in *UpdateTaskInput) (*UpdateTaskOutput, error) {
		body := in.Body
		patch := taskmgmt.UpdateTaskInput{
			RunnerID:          body.RunnerID,
			Name:              body.Name,
			Group:             body.Group,
			Description:       body.Description,
			ConcurrencyLimit:  body.ConcurrencyLimit,
			MaxQueueSize:      body.MaxQueueSize,
			RetryDelay:        body.RetryDelay,
			MaxRetries:        body.MaxRetries,
			Timeout:           body.Timeout,
			Env:               body.Env,
			GracefulStop:      body.GracefulStop,
			LogMaxSize:        body.LogMaxSize,
			LogOnFull:         body.LogOnFull,
			LogStorage:        logStoragePatch(body.LogStorage),
			Failures:          body.Failures,
			MaxCatchUpRuns:    body.MaxCatchUpRuns,
			Jitter:            body.Jitter,
			Instances:         body.Instances,
			Autostart:         body.Autostart,
			RestartDelay:      body.RestartDelay,
			BackoffResetAfter: body.BackoffResetAfter,
			Priority:          body.Priority,
			Script:            body.Script,
			InputDefinition:   body.InputDefinition,
			InputValues:       body.InputValues,
			Enabled:           body.Enabled,
			RetentionRuns:     body.RetentionRuns,
			RetentionInterval: msToDuration(body.RetentionInterval),
			Schedules:         toScheduleInputs(body.Schedules),
			Triggers:          toTriggerInputs(body.Triggers),
			Clear:             body.Clear,
		}
		if body.Distribution != nil {
			d := domain.Distribution(*body.Distribution)
			patch.Distribution = &d
		}
		if body.ConcurrencyBehavior != nil {
			cb := domain.ConcurrencyBehavior(*body.ConcurrencyBehavior)
			patch.ConcurrencyBehavior = &cb
		}
		if body.RestartPolicy != nil {
			rp := domain.RestartPolicy(*body.RestartPolicy)
			patch.RestartPolicy = &rp
		}
		if body.RetryBackoff != nil {
			rb := domain.RetryBackoff(*body.RetryBackoff)
			patch.RetryBackoff = &rb
		}
		if body.CatchUp != nil {
			cu := domain.MissedRunPolicy(*body.CatchUp)
			patch.CatchUp = &cu
		}
		if body.Kind != nil {
			k := domain.TaskKind(*body.Kind)
			patch.Kind = &k
		}
		if body.RestartBackoff != nil {
			sb := domain.ServiceRestartBackoff(*body.RestartBackoff)
			patch.RestartBackoff = &sb
		}
		if err := requireRunnableTargets(ctx, deps, in.OrgID, in.TaskID, patch.Triggers); err != nil {
			return nil, err
		}
		out, err := deps.Service.UpdateTask(ctx, in.OrgID, in.TaskID, patch)
		if err != nil {
			return nil, mapErr(err)
		}
		resp := &UpdateTaskOutput{}
		resp.Body.Task = toTaskWithChildrenDTO(out)
		return resp, nil
	})
}

func registerDelete(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID:   "tasks-delete",
		Method:        http.MethodDelete,
		Path:          "/api/v1/orgs/{orgId}/tasks/{taskId}",
		Summary:       "Delete task",
		Tags:          []string{"tasks"},
		DefaultStatus: http.StatusNoContent,
		Metadata: map[string]any{
			middleware.MetaPermissions: []string{"tasks.manage.delete"},
		},
	}, func(ctx context.Context, in *DeleteTaskInput) (*DeleteTaskOutput, error) {
		if err := deps.Service.DeleteTask(ctx, in.OrgID, in.TaskID); err != nil {
			return nil, mapErr(err)
		}
		return &DeleteTaskOutput{}, nil
	})
}

// requireRunnableTargets refuses a trigger target the caller can't run: a
// trigger starts its target's runs, so a grant scoped to some tasks must not
// reach others through a chain. Only targets the request adds are checked
// (sourceTaskID's existing ones, for an update, were allowed when added), so
// editing a task chained by someone with wider access still works.
func requireRunnableTargets(ctx context.Context, deps Deps, orgID, sourceTaskID string, in *[]taskmgmt.TriggerInput) error {
	if in == nil || len(*in) == 0 {
		return nil
	}
	sess, ok := middleware.SessionFromContext(ctx)
	if !ok {
		return huma.Error401Unauthorized("You are not signed in.")
	}
	existing := map[string]bool{}
	if sourceTaskID != "" {
		cur, err := deps.Service.GetTask(ctx, orgID, sourceTaskID)
		if err != nil {
			return mapErr(err)
		}
		for _, tr := range cur.Triggers {
			existing[tr.TargetTaskID] = true
		}
	}
	for _, tr := range *in {
		if existing[tr.TargetTaskID] {
			continue
		}
		target := tr.TargetTaskID
		param := func(name string) string {
			if name == "taskId" {
				return target
			}
			return ""
		}
		if !middleware.Permitted(ctx, deps.Service, nil, sess, "tasks.run.start", param) {
			return huma.Error403Forbidden("You can't run task " + target + ", so you can't make it a trigger target.")
		}
	}
	return nil
}

func toScheduleInputs(in *[]ScheduleInputDTO) *[]taskmgmt.ScheduleInput {
	if in == nil {
		return nil
	}
	out := make([]taskmgmt.ScheduleInput, len(*in))
	for i, s := range *in {
		out[i] = taskmgmt.ScheduleInput{
			Cron:        s.Cron,
			Timezone:    s.Timezone,
			InputValues: s.InputValues,
			Enabled:     s.Enabled,
		}
	}
	return &out
}

func msToDuration(ms *int64) *time.Duration {
	if ms == nil {
		return nil
	}
	// Saturate instead of wrapping: a huge value must fail the range check,
	// not come out as a few minutes.
	d := time.Duration(math.MaxInt64)
	if *ms < int64(d/time.Millisecond) {
		d = time.Duration(*ms) * time.Millisecond
	}
	return &d
}

func toTriggerInputs(in *[]TriggerInputDTO) *[]taskmgmt.TriggerInput {
	if in == nil {
		return nil
	}
	out := make([]taskmgmt.TriggerInput, len(*in))
	for i, tr := range *in {
		out[i] = taskmgmt.TriggerInput{
			TargetTaskID: tr.TargetTaskID,
			Condition:    domain.TaskTriggerCondition(tr.Condition),
		}
	}
	return &out
}

func mapErr(err error) error {
	switch {
	case errors.Is(err, taskmgmt.ErrTaskNotFound):
		return huma.Error404NotFound("Task not found.")
	case errors.Is(err, taskmgmt.ErrExecutionNotFound):
		return huma.Error404NotFound("Run not found.")
	case errors.Is(err, taskmgmt.ErrUnknownRunner):
		return huma.Error404NotFound("Runner not found.")
	case errors.Is(err, taskmgmt.ErrUnknownTriggerTarget):
		return huma.Error400BadRequest("Trigger target task not found: " + httpx.ErrDetail(err, taskmgmt.ErrUnknownTriggerTarget))
	case errors.Is(err, taskmgmt.ErrSelfTrigger):
		return huma.Error422UnprocessableEntity("A task can't trigger itself.")
	case errors.Is(err, taskmgmt.ErrRunnerIDImmutable):
		return huma.Error400BadRequest("A task can't move to another runner.")
	case errors.Is(err, taskmgmt.ErrInvalid):
		// The validation text names the field and value; the router drops the
		// package prefix and makes it a sentence.
		return huma.Error400BadRequest(err.Error())
	case errors.Is(err, taskmgmt.ErrTaskNameConflict):
		return huma.Error409Conflict("This runner already has a task with this name.")
	case errors.Is(err, taskmgmt.ErrStationDispatchOff):
		return huma.Error409Conflict("This runner doesn't accept tasks from Station. Restart its daemon with RUNWISP_ALLOW=station-defaults.")
	case errors.Is(err, taskmgmt.ErrTaskInSync):
		return huma.Error409Conflict("This task is defined in its runner's runwisp.toml. Disable it, or remove it from the TOML and delete it from the trash.")
	case errors.Is(err, taskmgmt.ErrNameInTrash):
		return huma.Error409Conflict("A task removed from this runner's runwisp.toml still holds this name in the trash. Delete it permanently first.")
	case errors.Is(err, core.ErrManualTriggerOff):
		return huma.Error409Conflict("manual_trigger is off in this service's runwisp.toml, so Station can't start, stop or restart it.")
	case errors.Is(err, taskmgmt.ErrTaskTrashed):
		return huma.Error409Conflict("This task was removed from its runner's runwisp.toml and is in the trash, so it can't be edited.")
	default:
		return err
	}
}

// logStoragePatch maps an optional API logStorage to the patch value.
func logStoragePatch(v *string) *domain.LogStorage {
	if v == nil {
		return nil
	}
	mode := domain.LogStorageFromAPI(*v)
	return &mode
}
