// Package runshandlers exposes the api module's manual-dispatch and
// manual-stop endpoints, plus the shared ExecutionDTO used by every list
// endpoint that projects an execution row.
package runshandlers

import (
	"context"
	"strconv"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/pagecursor"
)

// RunListParams are the query params every run list takes (org, task and
// runner): paging, filters and the sort. List inputs embed it.
type RunListParams struct {
	pagecursor.Params
	Status   string `query:"status"   doc:"filter on run status (exact match)"`
	Trigger  string `query:"trigger"  doc:"filter on trigger type (manual/schedule/success/failure/service)"`
	ExitCode string `query:"exitCode" doc:"filter on exit code (exact match)"`
	DateFrom string `query:"dateFrom" doc:"filter startedAt >= this yyyy-mm-dd (UTC)"`
	DateTo   string `query:"dateTo"   doc:"filter startedAt <= this yyyy-mm-dd (UTC, inclusive)"`
	Sort     string `query:"sort" enum:"created,duration" default:"created" doc:"created: by when the run was queued; duration: by how long it ran, unfinished runs as the shortest"`
	Dir      string `query:"dir"  enum:"asc,desc" default:"desc"`
}

// RunListPage is the body every run list answers with.
type RunListPage struct {
	Executions []RunDTO `json:"runs"`
	pagecursor.Page
}

// ErrBadCursor answers an after that isn't a cursor of this list and sort.
var ErrBadCursor = huma.Error400BadRequest("after is not a cursor of this list and sort.")

func (p RunListParams) cursorSort() string { return p.Sort + "." + p.Dir }

// BuildRunFilter parses the wire query params into a domain filter.
// Empty/unparseable values become "no filter" so a blank form field never
// narrows results. Dates are yyyy-mm-dd interpreted as UTC; dateTo is inclusive
// of the whole day. The human trigger name is encoded to its 1-char DB code.
func BuildRunFilter(p RunListParams, deletedOnly bool) (domain.ExecutionListFilter, error) {
	f := domain.ExecutionListFilter{
		Status:      p.Status,
		Sort:        p.Sort,
		Asc:         p.Dir == "asc",
		DeletedOnly: deletedOnly,
		Limit:       p.Limit,
		FromMS:      dayStartMS(p.DateFrom),
		ToMS:        dayEndMS(p.DateTo),
	}
	if f.Limit <= 0 {
		f.Limit = pagecursor.DefaultLimit
	}
	if p.Trigger != "" {
		f.Trigger = domain.TriggerType(p.Trigger).Encode()
	}
	if p.ExitCode != "" {
		if n, err := strconv.Atoi(p.ExitCode); err == nil {
			f.ExitCode = &n
		}
	}
	if p.After != "" {
		var k domain.RunListKey
		var err error
		if p.Sort == domain.RunSortDuration {
			err = pagecursor.Decode(p.After, p.cursorSort(), &k.DurationMs, &k.ID)
		} else {
			err = pagecursor.Decode(p.After, p.cursorSort(), &k.ID)
		}
		if err != nil {
			return f, ErrBadCursor
		}
		f.After = &k
	}
	return f, nil
}

// ToRunListPage projects one page of runs and its paging.
func ToRunListPage(ctx context.Context, p RunListParams, execs []domain.Execution, more bool, total *int, liveness *RunnerLivenessResolver) RunListPage {
	out := RunListPage{Executions: make([]RunDTO, len(execs))}
	for i, e := range execs {
		out.Executions[i] = ToRunDTO(e, liveness.Resolve(ctx, e))
	}
	if total != nil {
		out.SetTotal(*total)
	}
	if more {
		k := execs[len(execs)-1].ListKey()
		if p.Sort == domain.RunSortDuration {
			out.NextCursor = pagecursor.Encode(p.cursorSort(), k.DurationMs, k.ID)
		} else {
			out.NextCursor = pagecursor.Encode(p.cursorSort(), k.ID)
		}
	}
	return out
}

// dayStartMS returns the unix-ms start of the given yyyy-mm-dd (UTC), or 0 when
// empty/unparseable (the query's 0 = no-filter sentinel).
func dayStartMS(date string) int64 {
	if date == "" {
		return 0
	}
	t, err := time.Parse("2006-01-02", date)
	if err != nil {
		return 0
	}
	return t.UTC().UnixMilli()
}

// dayEndMS returns the unix-ms last instant of the given yyyy-mm-dd (UTC), so a
// started_at <= dateTo comparison includes the whole day.
func dayEndMS(date string) int64 {
	if date == "" {
		return 0
	}
	t, err := time.Parse("2006-01-02", date)
	if err != nil {
		return 0
	}
	return t.UTC().Add(24*time.Hour - time.Millisecond).UnixMilli()
}

// ExecutionDTO is the wire projection of an execution row. Shared across
// runner-scoped and task-scoped list endpoints so the dashboard sees a
// single OpenAPI schema for either source.
type RunDTO struct {
	ID              string `json:"id"`
	TaskID          string `json:"taskId"`
	TaskName        string `json:"taskName,omitempty" doc:"the task's name; set by the run lists"`
	TaskDisplayName string `json:"taskDisplayName,omitempty" doc:"the task's displayName; set by the run lists"`
	TaskCounter     int64  `json:"taskCounter" doc:"The run's number within its task (1, 2, ...), shown as #n"`
	RunnerID        string `json:"runnerId"`
	Status          string `json:"status" enum:"pending,dispatched,running,ok,err,stopping,stopped,skip,timeout,crashed"`
	Trigger         string `json:"trigger" enum:"manual,schedule,success,failure,service"`
	// Instance is a service run's 0-based instance slot.
	Instance *int `json:"instance,omitempty" doc:"a service run's 0-based instance slot"`
	// Retry lineage: which run of the same task this one retries, and the
	// how-manyth retry it is. Both absent on a run that isn't a retry.
	RetryAttempt int    `json:"retryAttempt,omitempty" doc:"1 for the first retry of a failed run, 2 for the second, ...; absent when not a retry"`
	RetryOfRunID string `json:"retryOfRunId,omitempty" doc:"the run of the same task this one retries"`
	// Who ran or stopped it by hand. The names are filled only by the
	// single-execution read; an id without a name is a deleted user.
	TriggeredByUserID   string `json:"triggeredByUserId,omitempty" doc:"the user who ran it by hand (directly or through their API token)"`
	TriggeredByUserName string `json:"triggeredByUserName,omitempty" doc:"single-run read only: that user's name; absent when the user no longer exists"`
	StoppedByUserID     string `json:"stoppedByUserId,omitempty" doc:"the user who asked to stop it"`
	StoppedByUserName   string `json:"stoppedByUserName,omitempty" doc:"single-run read only: that user's name; absent when the user no longer exists"`
	// EndReason explains a non-OK terminal (and rides intermediate states for
	// the dashboard banner). Empty until set.
	EndReason   string            `json:"endReason,omitempty"`
	ExitCode    *int              `json:"exitCode,omitempty"`
	InputValues map[string]string `json:"inputValues,omitempty"`
	DurationMs  *int64            `json:"durationMs,omitempty" doc:"finishedAt − startedAt in milliseconds, populated only when both ends exist"`
	// Terminal report from the daemon; absent when it was not reported.
	IsFailure       *bool  `json:"isFailure,omitempty" doc:"the task's failures verdict; false on an err run means the policy excluded it"`
	PeakMemoryBytes *int64 `json:"peakMemoryBytes,omitempty" doc:"highest resident memory of the run's process group, in bytes"`
	CPUTimeMs       *int64 `json:"cpuTimeMs,omitempty" doc:"user plus system CPU time of the run's processes, in milliseconds"`
	// DispatchAttempts counts dispatch_after pushes (offline-backoff + queue
	// backoff) while the row is pending: it drives the "attempt N" text on the
	// offline-wait banner. 0 until first deferred.
	DispatchAttempts int `json:"dispatchAttempts,omitempty" doc:"Backoff deferrals so far while pending (offline runner / full queue)"`
	// AckAttempts counts ack-timeout re-dispatches once the row is dispatched.
	// 0 on first dispatch; >0 means the runner missed earlier ack deadlines.
	AckAttempts int `json:"ackAttempts,omitempty" doc:"Ack-timeout re-dispatches so far; 0 on the first dispatch"`
	// RunnerOnline tells the dashboard whether a still-pending row's runner has
	// a live connection right now, so the banner can distinguish "runner
	// offline" from "queued, waiting for a free slot". Resolved from the live
	// registry; nil for non-pending rows (and when liveness can't be resolved).
	RunnerOnline *bool `json:"runnerOnline,omitempty" doc:"Pending-only: whether the runner currently has a live connection"`
	HasStoredLog bool  `json:"hasStoredLog" doc:"Terminal and its log is stored on the station, so it downloads even while the runner is offline"`
	// CreatedAt is the queuedAt anchor (when the pending row was inserted).
	CreatedAt time.Time `json:"createdAt"`
	// NextDispatchAt is the next scheduled dispatch attempt, only meaningful
	// while pending (offline-runner / queue backoff).
	NextDispatchAt *time.Time `json:"nextDispatchAt,omitempty"`
	// DaemonAckedAt is when the daemon confirmed receipt (the dispatch's ok result).
	DaemonAckedAt *time.Time `json:"daemonAckedAt,omitempty"`
	// ExpectedTerminalBy is the timeout reaper's deadline for a running run.
	ExpectedTerminalBy *time.Time `json:"expectedTerminalBy,omitempty"`
	StartedAt          *time.Time `json:"startedAt,omitempty"`
	FinishedAt         *time.Time `json:"finishedAt,omitempty"`
	UpdatedAt          time.Time  `json:"updatedAt"`
	// DeletedAt is set only on rows returned with deleted=true (the trash
	// view): the default (non-deleted) list excludes soft-deleted rows, so
	// it is absent there.
	DeletedAt *time.Time `json:"deletedAt,omitempty"`
}

// ToExecutionDTO converts a domain row to the wire shape. runnerOnline is the
// caller-resolved live-registry verdict for a pending row's runner (nil for
// non-pending rows, or when liveness wasn't resolved); it only lands on the
// DTO while the row is pending.
func ToRunDTO(e domain.Execution, runnerOnline *bool) RunDTO {
	dto := RunDTO{
		HasStoredLog:       e.Status.IsTerminal() && e.LogPath != nil && *e.LogPath != "",
		ID:                 e.ID,
		TaskID:             e.TaskID,
		TaskName:           e.TaskName,
		TaskDisplayName:    e.TaskDisplayName,
		TaskCounter:        e.TaskCounter,
		RunnerID:           e.RunnerID,
		Status:             string(e.Status),
		Trigger:            string(e.TriggeredBy.Decode()),
		Instance:           e.ServiceInstance,
		ExitCode:           e.ExitCode,
		InputValues:        e.InputValues,
		IsFailure:          e.IsFailure,
		PeakMemoryBytes:    e.PeakMemoryBytes,
		CPUTimeMs:          e.CPUTimeMs,
		DispatchAttempts:   e.DispatchAttempts,
		AckAttempts:        e.AckAttempts,
		CreatedAt:          e.CreatedAt,
		DaemonAckedAt:      e.DaemonAckedAt,
		ExpectedTerminalBy: e.ExpectedTerminalBy,
		StartedAt:          e.StartedAt,
		FinishedAt:         e.FinishedAt,
		UpdatedAt:          e.UpdatedAt,
		DeletedAt:          e.DeletedAt,
	}
	// nextDispatchAt + runnerOnline are only meaningful while pending
	// (offline/queue backoff); once dispatched they would mislead the dashboard.
	if e.Status == domain.ExecutionStatusPending {
		dto.NextDispatchAt = e.DispatchAfter
		dto.RunnerOnline = runnerOnline
	}
	if e.EndReason != nil {
		dto.EndReason = string(*e.EndReason)
	}
	if e.RetryOfExecutionID != nil {
		dto.RetryOfRunID = *e.RetryOfExecutionID
		dto.RetryAttempt = e.RetryAttempt
	}
	if e.TriggeredByUserID != nil {
		dto.TriggeredByUserID = *e.TriggeredByUserID
	}
	if e.StoppedByUserID != nil {
		dto.StoppedByUserID = *e.StoppedByUserID
	}
	if e.StartedAt != nil && e.FinishedAt != nil {
		ms := e.FinishedAt.Sub(*e.StartedAt).Milliseconds()
		dto.DurationMs = &ms
	}
	return dto
}

// ListRunsInput binds GET /api/v1/orgs/{orgId}/runs: the paging, filters and
// sort every run list takes, plus optional runner and task narrowing. With no
// params it is the newest-first org-wide read the dashboard overview uses.
type ListRunsInput struct {
	OrgID string `path:"orgId"`
	RunListParams
	RunnerID string `query:"runnerId" doc:"only runs assigned to this runner"`
	TaskID   string `query:"taskId"   doc:"only runs of this task"`
	Deleted  bool   `query:"deleted" doc:"show only soft-deleted (trashed) runs instead of live ones"`
}

// ListRunsOutput is one page of the org's runs.
type ListRunsOutput struct {
	Body RunListPage
}

// DispatchInput is the body + path bindings for POST .../tasks/{taskId}/dispatch.
type DispatchInput struct {
	OrgID          string `path:"orgId"`
	RunnerID       string `path:"runnerId"`
	TaskID         string `path:"taskId" doc:"the task's id, or its name on the runner"`
	IdempotencyKey string `header:"Idempotency-Key"`
	Body           struct {
		InputValues map[string]string `json:"inputValues,omitempty"`
		Priority    int               `json:"priority,omitempty"`
	}
}

// DispatchOutput returns 202 Accepted with the pre-minted execution ID. The
// row is created asynchronously by the scheduler: the ID lets the dashboard
// navigate to the execution page immediately (with a brief 404 grace while
// the insert lands). Idempotency-Key replays return the same ID because the
// idempotency middleware caches the whole response body.
type DispatchOutput struct {
	Body struct {
		Accepted    bool   `json:"accepted"`
		ExecutionID string `json:"runId" doc:"Pre-minted run row ID; the row appears once the scheduler processes the enqueue"`
	}
}

// StopInput captures POST .../runs/{runId}/stop.
type StopInput struct {
	OrgID       string `path:"orgId"`
	RunnerID    string `path:"runnerId"`
	ExecutionID string `path:"runId"`
	Body        struct {
		Reason string `json:"reason,omitempty"`
	}
}

// StopOutput carries the resolved stop status (set by the handler from the
// service outcome): 202 Accepted when the stop was requested (stopping: a
// queued run ends right away, a running one once its runner stops it), 204
// No Content when the execution was already terminal (nothing to do). The
// outcome is surfaced in the body so the dashboard can say what happened.
type StopOutput struct {
	Status int
	Body   struct {
		Outcome string `json:"outcome" enum:"stopping,noop" doc:"stopping = stop requested (a queued run ends right away, a running one when its runner stops it, waiting for a runner that is reconnecting); noop = already terminal"`
	}
}

// LogDownloadInput captures GET .../runs/{runId}/logs/download.
type LogDownloadInput struct {
	OrgID       string `path:"orgId"`
	RunnerID    string `path:"runnerId"`
	ExecutionID string `path:"runId"`
}

// LogDownloadOutput is a 302 redirect to the signed storage GET URL.
type LogDownloadOutput struct {
	Status   int
	Location string `header:"Location"`
}

// LogPartsOutput lists signed GET URLs for the stored parts of a log, in
// order; concatenated (each gunzipped) they are the log.
type LogPartsOutput struct {
	Body struct {
		Parts []string `json:"parts" doc:"Signed, short-lived GET URLs of the gzip-compressed log parts, in order: the archive alone, or the chunks a streamed run uploaded before its runner went away."`
	}
}

