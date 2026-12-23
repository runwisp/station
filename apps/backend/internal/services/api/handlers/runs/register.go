package runshandlers

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/platform/httpx"
	"github.com/runwisp/station-backend/internal/rbac"
	"github.com/runwisp/station-backend/internal/services/api/dispatchmgmt"
	"github.com/runwisp/station-backend/internal/services/api/logreplay"
	"github.com/runwisp/station-backend/internal/services/api/logsearch"
)

// maxLogRangeLimit caps (and defaults) the lines-per-page of the log range
// endpoint, matching the daemon-side replay clamp (maxProtocolLogLines).
// Must stay >= the LogConsole fetch chunk size (4096) or a chunk can never
// complete and the dashboard re-requests it forever.
const maxLogRangeLimit = 5000

// archiveSettle is how long a finished run's empty log is given to turn up as
// an archive. The runner reports the upload right after it deletes its copy,
// so the gap is one message to the station.
const archiveSettle = 500 * time.Millisecond

// Replayer fetches a bounded log-line window live from the daemon.
// Implemented by *logreplay.Service; an interface so handler tests can stub
// the request-reply round-trip.
type Replayer interface {
	Replay(ctx context.Context, in logreplay.Input) (logreplay.Page, error)
}

// Deps is the bundle of collaborators every handler in this package needs.
type Deps struct {
	Service *dispatchmgmt.Service
	// Replay backs the log range endpoint. May be nil for gen-openapi.
	Replay Replayer
	// Search backs the per-execution and task-scoped log search endpoints.
	// May be nil for gen-openapi.
	Search Searcher
	// Registry resolves runnerOnline for pending rows in the org-wide list.
	// Read-only live-registry lookup, cached per runner per response; nil is safe.
	Registry core.LiveConnectionLister
}

// Register mounts the dispatch + stop + log + timeline + org-wide list
// endpoints on api.
func Register(api huma.API, deps Deps) {
	registerDispatch(api, deps)
	registerStop(api, deps)
	registerEvents(api, deps)
	registerLogDownload(api, deps)
	registerLogParts(api, deps)
	registerLogRange(api, deps)
	registerLogSearch(api, deps)
	registerTaskLogSearch(api, deps)
	registerList(api, deps)
	registerSummary(api, deps)
	registerBulk(api, deps)
}

func registerList(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "runs-list",
		Method:      http.MethodGet,
		Path:        "/api/v1/orgs/{orgId}/runs",
		Summary:     "List runs org-wide",
		Description: "Returns the org's runs across all runners and tasks, newest first by default, one page at a time, with the same filters and sorts as the runner- and task-scoped lists plus optional runnerId/taskId narrowing (taskId repeats, for one task's copies on several runners). Powers the Runs page and the dashboard overview without fanning out one request per runner.",
		Tags:        []string{"runs"},
		Metadata:    middleware.NeedsScoped("tasks.read"),
	}, func(ctx context.Context, in *ListRunsInput) (*ListRunsOutput, error) {
		filter, err := BuildRunFilter(in.RunListParams, in.Deleted)
		if err != nil {
			return nil, err
		}
		filter.RunnerID, filter.TaskIDs = in.RunnerID, in.TaskIDs
		filter.Scope = middleware.TaskScopeFrom(ctx)
		execs, more, total, err := deps.Service.ListExecutions(ctx, in.OrgID, filter)
		if err != nil {
			return nil, mapErr(err)
		}
		liveness := NewRunnerLivenessResolver(deps.Registry, in.OrgID)
		out := &ListRunsOutput{Body: ToRunListPage(in.RunListParams, execs, more, total, liveness)}
		return out, nil
	})
}

func registerEvents(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "runs-events",
		Method:      http.MethodGet,
		Path:        "/api/v1/orgs/{orgId}/runners/{runnerId}/runs/{runId}/events",
		Summary:     "Get a run's lifecycle timeline",
		Description: "Returns the per-run event timeline (oldest-first): enqueued, dispatched, daemon-acked, running, redispatched, protocol-error, terminal, etc. Powers the dashboard's 'what is this run waiting for and why' view.",
		Tags:        []string{"runs"},
		Metadata:    middleware.Needs("tasks.read"),
	}, func(ctx context.Context, in *RunEventsInput) (*RunEventsOutput, error) {
		events, err := deps.Service.ExecutionEvents(ctx, dispatchmgmt.RunRef{
			OrgID:       in.OrgID,
			RunnerID:    in.RunnerID,
			ExecutionID: in.ExecutionID,
		})
		if err != nil {
			return nil, mapErr(err)
		}
		out := &RunEventsOutput{}
		out.Body.Events = httpx.MapSlice(events, toRunEventDTO)
		return out, nil
	})
}

// permInputs lets a dispatch pass input values; without it a run starts
// with the task's defaults.
const permInputs = "tasks.run.inputs"

func registerDispatch(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID:   "runs-dispatch",
		Method:        http.MethodPost,
		Path:          "/api/v1/orgs/{orgId}/runners/{runnerId}/tasks/{taskId}/dispatch",
		Summary:       "Manually dispatch a task",
		Description:   "Starts a run now. inputValues override the task's parameter defaults and need tasks.run.inputs; without them the run uses the defaults.",
		Tags:          []string{"runs"},
		DefaultStatus: http.StatusAccepted,
		Metadata:      middleware.Needs("tasks.run.start"),
	}, func(ctx context.Context, in *DispatchInput) (*DispatchOutput, error) {
		if len(in.Body.InputValues) > 0 {
			sess, _ := middleware.SessionFromContext(ctx)
			if !middleware.Permitted(ctx, nil, deps.Service, sess, permInputs, middleware.PathIDs(in.TaskID, in.RunnerID)) {
				return nil, huma.Error403Forbidden("You can start this task only with its default input values. Choosing them needs: " + rbac.PermissionLabel(permInputs))
			}
		}
		executionID, err := deps.Service.Dispatch(ctx, dispatchmgmt.DispatchInput{
			OrgID:          in.OrgID,
			RunnerID:       in.RunnerID,
			TaskID:         in.TaskID,
			InputValues:    in.Body.InputValues,
			Priority:       in.Body.Priority,
			IdempotencyKey: in.IdempotencyKey,
		})
		if err != nil {
			return nil, mapErr(err)
		}
		out := &DispatchOutput{}
		out.Body.Accepted = true
		out.Body.ExecutionID = executionID
		return out, nil
	})
}

func registerStop(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID:   "runs-stop",
		Method:        http.MethodPost,
		Path:          "/api/v1/orgs/{orgId}/runners/{runnerId}/runs/{runId}/stop",
		Summary:       "Stop a run",
		Description:   "202 Accepted when the stop was requested (outcome=stopping): a queued run ends right away, a running one when its runner stops it, waiting for a runner that is reconnecting; if the runner never answers, the run ends stopped/abandoned and the stop is sent again when the runner reconnects still running it. A run that ended crashed because its runner disconnected may still be running there, so it is stopped the same way (it ends stopped/abandoned until the runner reports). 204 No Content when the run was otherwise already terminal (outcome=noop).",
		Tags:          []string{"runs"},
		DefaultStatus: http.StatusAccepted,
		Metadata:      middleware.Needs("tasks.run.stop"),
	}, func(ctx context.Context, in *StopInput) (*StopOutput, error) {
		outcome, err := deps.Service.Stop(ctx, dispatchmgmt.StopInput{
			OrgID:       in.OrgID,
			RunnerID:    in.RunnerID,
			ExecutionID: in.ExecutionID,
			Reason:      in.Body.Reason,
		})
		if err != nil {
			return nil, mapErr(err)
		}
		out := &StopOutput{}
		switch outcome {
		case dispatchmgmt.StopOutcomeStopped:
			out.Status = http.StatusAccepted
			out.Body.Outcome = "stopping"
		default: // StopOutcomeNoOp
			out.Status = http.StatusNoContent
			out.Body.Outcome = "noop"
		}
		return out, nil
	})
}

func registerLogDownload(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID:   "runs-logs-download",
		Method:        http.MethodGet,
		Path:          "/api/v1/orgs/{orgId}/runners/{runnerId}/runs/{runId}/logs/download",
		Summary:       "Get a signed download URL for a run's archived log",
		Description:   "Returns 302 with the Location header pointing at a short-lived signed storage GET URL. 404 when the run is not yet terminal or has no single archive: a run whose runner died mid-stream keeps only its chunks, which logs/parts lists.",
		Tags:          []string{"runs"},
		DefaultStatus: http.StatusFound,
		Metadata:      middleware.Needs("logs.read"),
	}, func(ctx context.Context, in *LogDownloadInput) (*LogDownloadOutput, error) {
		url, err := deps.Service.LogDownload(ctx, dispatchmgmt.RunRef{
			OrgID:       in.OrgID,
			RunnerID:    in.RunnerID,
			ExecutionID: in.ExecutionID,
		})
		if err != nil {
			return nil, mapErr(err)
		}
		return &LogDownloadOutput{Status: http.StatusFound, Location: url}, nil
	})
}

func registerLogParts(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "runs-logs-parts",
		Method:      http.MethodGet,
		Path:        "/api/v1/orgs/{orgId}/runners/{runnerId}/runs/{runId}/logs/parts",
		Summary:     "List signed download URLs for the stored parts of a run's log",
		Description: "Returns the archived log as one part, or, for a streamed run whose runner went away before uploading its archive, the chunks it uploaded while running. 404 when the run is not yet terminal or nothing was stored (for example, its log stays on the runner).",
		Tags:        []string{"runs"},
		Metadata:    middleware.Needs("logs.read"),
	}, func(ctx context.Context, in *LogDownloadInput) (*LogPartsOutput, error) {
		parts, firstLine, err := deps.Service.LogParts(ctx, dispatchmgmt.RunRef{
			OrgID:       in.OrgID,
			RunnerID:    in.RunnerID,
			ExecutionID: in.ExecutionID,
		})
		if err != nil {
			return nil, mapErr(err)
		}
		out := &LogPartsOutput{}
		out.Body.Parts = parts
		out.Body.FirstLine = firstLine
		return out, nil
	})
}

func registerLogRange(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "runs-logs-range",
		Method:      http.MethodGet,
		Path:        "/api/v1/orgs/{orgId}/runners/{runnerId}/runs/{runId}/logs",
		Summary:     "Fetch a page of run log lines",
		Description: "Fetches a bounded window of absolutely-numbered log lines: from the copy stored on the station once the run ended, otherwise live from the runner. Negative fromLine means tail (e.g. -1000 = last 1000 lines). final is true only once the page reaches the end of a terminal run; a stored log is read up to its first 512 MiB. 504 when the runner has to answer and does not reply.",
		Tags:        []string{"runs"},
		Metadata:    middleware.Needs("logs.read"),
	}, func(ctx context.Context, in *LogRangeInput) (*LogRangeOutput, error) {
		// The replay goes straight to the runner, which would answer for any
		// execution id; check the run is this runner's first, as the other
		// run routes do.
		if _, err := deps.Service.ExecutionTaskID(ctx, in.OrgID, in.RunnerID, in.ExecutionID); err != nil {
			return nil, mapErr(err)
		}
		limit := in.Limit
		if limit <= 0 || limit > maxLogRangeLimit {
			limit = maxLogRangeLimit
		}
		page, err := logPage(ctx, deps, logreplay.Input{
			OrgID:       in.OrgID,
			RunnerID:    in.RunnerID,
			ExecutionID: in.ExecutionID,
			FromLine:    in.FromLine,
			Limit:       limit,
		})
		if err != nil {
			return nil, mapErr(err)
		}
		out := &LogRangeOutput{}
		out.Body.Lines = make([]LogLineDTO, 0, len(page.Lines))
		for _, ln := range page.Lines {
			out.Body.Lines = append(out.Body.Lines, LogLineDTO{
				N:         ln.N,
				Ts:        ln.Ts,
				Stream:    ln.Stream,
				Text:      ln.Text,
				Continued: ln.Continued,
				Truncated: ln.Truncated,
			})
		}
		out.Body.Final = page.Final
		return out, nil
	})
}

// logPage reads a page of a run's log where it is: the archive on the station,
// else the runner, which deletes its copy once the archive is uploaded. When
// the runner has nothing (the archive arrived meanwhile) or can't answer, what
// the station stores is the log, a streamed run's chunks included.
func logPage(ctx context.Context, deps Deps, in logreplay.Input) (logreplay.Page, error) {
	run := dispatchmgmt.RunRef{OrgID: in.OrgID, RunnerID: in.RunnerID, ExecutionID: in.ExecutionID}
	lines, final, err := deps.Service.ReadStoredLog(ctx, run, in.FromLine, in.Limit, true)
	if !errors.Is(err, dispatchmgmt.ErrLogNotAvailable) {
		return logreplay.Page{Lines: lines, Final: final}, err
	}
	page, replayErr := deps.Replay.Replay(ctx, in)
	if replayErr == nil && len(page.Lines) > 0 {
		return page, nil
	}
	lines, final, err = deps.Service.ReadStoredLog(ctx, run, in.FromLine, in.Limit, false)
	if errors.Is(err, dispatchmgmt.ErrLogNotAvailable) && replayErr == nil && page.Final {
		// A finished run without a line: it printed nothing, or the runner has
		// just deleted its copy and the archive isn't recorded yet.
		select {
		case <-time.After(archiveSettle):
		case <-ctx.Done():
			return logreplay.Page{}, ctx.Err()
		}
		lines, final, err = deps.Service.ReadStoredLog(ctx, run, in.FromLine, in.Limit, false)
	}
	if errors.Is(err, dispatchmgmt.ErrLogNotAvailable) {
		return page, replayErr
	}
	return logreplay.Page{Lines: lines, Final: final}, err
}

func mapErr(err error) error {
	switch {
	case errors.Is(err, dispatchmgmt.ErrRunnerNotFound):
		return huma.Error404NotFound("Runner not found.")
	case errors.Is(err, dispatchmgmt.ErrTaskNotFound):
		return huma.Error404NotFound("Task not found.")
	case errors.Is(err, dispatchmgmt.ErrExecutionNotFound), errors.Is(err, dispatchmgmt.ErrExecutionRunnerMismatch):
		// A run of another runner is not found under this one.
		return huma.Error404NotFound("Run not found.")
	case errors.Is(err, dispatchmgmt.ErrLogNotAvailable):
		return huma.Error404NotFound("The log archive isn't available.")
	case errors.Is(err, dispatchmgmt.ErrTaskRunnerMismatch):
		return huma.Error400BadRequest("This task doesn't belong to this runner.")
	case errors.Is(err, dispatchmgmt.ErrTaskOutOfSync):
		return huma.Error409Conflict("This task is no longer in the runner's configuration.")
	case errors.Is(err, dispatchmgmt.ErrRunnerCantRun):
		return huma.Error409Conflict(httpx.ErrDetail(err, dispatchmgmt.ErrRunnerCantRun))
	case errors.Is(err, dispatchmgmt.ErrRunnerDisabled):
		return huma.Error409Conflict("This runner is disabled. Enable it to run tasks.")
	case errors.Is(err, dispatchmgmt.ErrCannotDispatchService):
		return huma.Error409Conflict("This is a service, not a one-off task. Start, stop or restart it from the Service tab instead.")
	case errors.Is(err, core.ErrManualTriggerOff):
		return huma.Error409Conflict("manual_trigger is off in this task's runwisp.toml, so it only runs on its own schedule.")
	case errors.Is(err, dispatchmgmt.ErrInvalidInputValues):
		return huma.Error400BadRequest(err.Error())
	case errors.Is(err, core.ErrRunnerOffline):
		return huma.Error409Conflict("The runner is offline. Its logs are readable again once it reconnects.")
	case errors.Is(err, core.ErrRunDaemonOffline):
		return huma.Error409Conflict("The daemon that ran this run is offline. Its logs are readable again once it reconnects.")
	case errors.Is(err, logreplay.ErrNoReply), errors.Is(err, logsearch.ErrNoReply):
		return huma.Error504GatewayTimeout("The runner didn't reply. Try again.")
	case errors.Is(err, logreplay.ErrRefused), errors.Is(err, logsearch.ErrRefused):
		return huma.Error502BadGateway("The runner couldn't read this log.", err)
	case errors.Is(err, dispatchmgmt.ErrInvalidSearch):
		return huma.Error400BadRequest(err.Error())
	default:
		return err
	}
}
