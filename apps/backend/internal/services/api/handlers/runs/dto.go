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
	"github.com/runwisp/station-backend/internal/logobject"
	"github.com/runwisp/station-backend/internal/platform/pagecursor"
)

// RunListParams are the query params every run list takes (org, task and
// runner): paging, filters and the sort. List inputs embed it.
type RunListParams struct {
	pagecursor.Params
	Status   string `query:"status"   doc:"filter on run status (exact match)"`
	Trigger  string `query:"trigger"  doc:"filter on trigger type (manual/schedule/success/failure/service)"`
	ExitCode string `query:"exitCode" doc:"filter on exit code (exact match)"`
	DateFrom string `query:"dateFrom" doc:"runs from this RFC 3339 time or yyyy-mm-dd (UTC) on, by when they started or, if they never did, were created"`
	DateTo   string `query:"dateTo"   doc:"runs up to this RFC 3339 time or yyyy-mm-dd (UTC, inclusive), by when they started or, if they never did, were created"`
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
// narrows results. A bare yyyy-mm-dd date is a UTC day; dateTo is inclusive
// of the whole day. The human trigger name is encoded to its 1-char DB code.
func BuildRunFilter(p RunListParams, deletedOnly bool) (domain.ExecutionListFilter, error) {
	f := domain.ExecutionListFilter{
		Status:      p.Status,
		Sort:        p.Sort,
		Asc:         p.Dir == "asc",
		DeletedOnly: deletedOnly,
		Limit:       p.Limit,
		FromMS:      dateMS(p.DateFrom, 0),
		ToMS:        dateMS(p.DateTo, 24*time.Hour-time.Millisecond),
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
func ToRunListPage(p RunListParams, execs []domain.Execution, more bool, total *int, liveness *RunnerLivenessResolver) RunListPage {
	out := RunListPage{Executions: make([]RunDTO, len(execs))}
	for i, e := range execs {
		out.Executions[i] = ToRunDTO(e, liveness.Resolve(e))
	}
	out.SetTotal(total)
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

// dateMS returns date in unix ms: an RFC 3339 instant as it is, a yyyy-mm-dd as
// the start of that UTC day plus endOfDay. 0 (the query's no-filter sentinel)
// when empty or unparseable.
func dateMS(date string, endOfDay time.Duration) int64 {
	if t, err := time.Parse(time.RFC3339, date); err == nil {
		return t.UnixMilli()
	}
	t, err := time.Parse(time.DateOnly, date)
	if err != nil {
		return 0
	}
	return t.Add(endOfDay).UnixMilli()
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
	Signal      string            `json:"signal,omitempty" doc:"name of the signal that killed the run's process, e.g. SIGKILL, or SIG<number> when unnamed (exitCode is then absent)"`
	InputValues map[string]string `json:"inputValues,omitempty"`
	DurationMs  *int64            `json:"durationMs,omitempty" doc:"finishedAt − startedAt in milliseconds, populated only when both ends exist"`
	// Terminal report from the daemon; absent when it was not reported.
	IsFailure        *bool  `json:"isFailure,omitempty" doc:"the task's failures verdict, which decides ok or err: an ok run with a non-zero exit code means the policy excluded it"`
	PeakMemoryBytes  *int64 `json:"peakMemoryBytes,omitempty" doc:"highest resident memory of the run's process group, in bytes"`
	CPUTimeMs        *int64 `json:"cpuTimeMs,omitempty" doc:"user plus system CPU time of the run's processes, in milliseconds"`
	MemoryKiBSeconds *int64 `json:"memoryKibSeconds,omitempty" doc:"memory of the run's processes times how long they held it, in KiB x seconds"`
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
		HasStoredLog:       hasStoredLog(e),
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
		Signal:             e.Signal,
		InputValues:        e.InputValues,
		IsFailure:          e.IsFailure,
		PeakMemoryBytes:    e.PeakMemoryBytes,
		CPUTimeMs:          e.CPUTimeMs,
		MemoryKiBSeconds:   e.MemoryKiBSeconds,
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

// hasStoredLog reports whether a terminal run's log is stored on the station.
// A streamed run's log_path is its chunk prefix from dispatch on, so one that
// never started (the runner rejected it) points at no chunks at all.
func hasStoredLog(e domain.Execution) bool {
	if !e.Status.IsTerminal() || e.LogPath == nil || *e.LogPath == "" {
		return false
	}
	return e.StartedAt != nil || !logobject.IsChunkPrefix(*e.LogPath)
}

// ListRunsInput binds GET /api/v1/orgs/{orgId}/runs: the paging, filters and
// sort every run list takes, plus optional runner and task narrowing. With no
// params it is the newest-first org-wide read the dashboard overview uses.
type ListRunsInput struct {
	OrgID string `path:"orgId"`
	RunListParams
	RunnerID string   `query:"runnerId" doc:"only runs assigned to this runner"`
	TaskIDs  []string `query:"taskId,explode" maxItems:"200" doc:"only runs of these tasks; repeat it for one task's copies on several runners"`
	Deleted  bool     `query:"deleted" doc:"show only soft-deleted (trashed) runs instead of live ones"`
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
		Parts     []string `json:"parts" doc:"Signed, short-lived GET URLs of the gzip-compressed log parts, in order: the archive alone, or the chunks a streamed run uploaded before its runner went away."`
		FirstLine int64    `json:"firstLine" doc:"Absolute line number of the log's first line; the runner rotated the lines before it away."`
	}
}

// ExecutionEventsInput captures GET .../runs/{runId}/events.
type RunEventsInput struct {
	OrgID       string `path:"orgId"`
	RunnerID    string `path:"runnerId"`
	ExecutionID string `path:"runId"`
}

// ExecutionEventDTO is one timeline entry, oldest-first on the wire.
type RunEventDTO struct {
	ID     string    `json:"id"`
	TS     time.Time `json:"ts"`
	Kind   string    `json:"kind"`
	Detail string    `json:"detail,omitempty"`
}

// ExecutionEventsOutput returns the per-execution timeline.
type RunEventsOutput struct {
	Body struct {
		Events []RunEventDTO `json:"events"`
	}
}

func toRunEventDTO(e domain.ExecutionEvent) RunEventDTO {
	return RunEventDTO{
		ID:     e.ID,
		TS:     e.TS,
		Kind:   string(e.Kind),
		Detail: e.Detail,
	}
}

// LogRangeInput captures GET .../runs/{runId}/logs: an
// on-demand page of log lines (see logPage for where from). fromLine is the
// absolute starting line; negative means "tail" (e.g. -1000 = last 1000
// lines).
type LogRangeInput struct {
	OrgID       string `path:"orgId"`
	RunnerID    string `path:"runnerId"`
	ExecutionID string `path:"runId"`
	FromLine    int64  `query:"fromLine" doc:"Absolute starting line; negative = tail (e.g. -1000 = last 1000 lines)"`
	Limit       int64  `query:"limit" minimum:"1" maximum:"5000" doc:"Max lines to return (default 5000)"`
}

// LogLineDTO is one absolutely-numbered log line.
type LogLineDTO struct {
	N         int64  `json:"n" doc:"Absolute, monotonically increasing line index"`
	Ts        int64  `json:"ts,omitempty" doc:"Unix milliseconds; 0 if unavailable"`
	Stream    string `json:"stream" enum:"stdout,stderr,system"`
	Text      string `json:"text"`
	Continued bool   `json:"continued,omitempty" doc:"True if this segment continues an oversized split line"`
	Truncated bool   `json:"truncated,omitempty" doc:"The text was cut off: a search hit's at 4 KiB, a live line's to fit the runner's message size"`
}

// LogRangeOutput is one page of lines. Final is only true when the page
// reaches the end of the log AND the run is terminal.
type LogRangeOutput struct {
	Body struct {
		Lines []LogLineDTO `json:"lines"`
		Final bool         `json:"final"`
	}
}

// LogSearchInput captures GET .../runs/{runId}/logs/search: a
// full-text grep of one execution's live/recent on-disk log on the runner.
// fromLine resumes a paginated scan (skip lines whose absolute number is
// <= fromLine).
type LogSearchInput struct {
	OrgID         string `path:"orgId"`
	RunnerID      string `path:"runnerId"`
	ExecutionID   string `path:"runId"`
	Q             string `query:"q" minLength:"1" maxLength:"1024" doc:"Substring (or RE2 regex when regex=true) to search for"`
	Regex         bool   `query:"regex" doc:"Treat q as an RE2 regular expression"`
	CaseSensitive bool   `query:"case" doc:"Match case-sensitively (default is case-insensitive)"`
	Limit         int64  `query:"limit" minimum:"1" maximum:"1000" doc:"Max hits to return (default 200)"`
	FromLine      int64  `query:"fromLine" minimum:"0" doc:"Resume cursor: skip lines whose absolute number is <= fromLine"`
}

// LogSearchOutput is one page of matching lines for a single execution.
// Exhausted is true when the daemon scanned the whole on-disk log; otherwise
// nextLine is the resume cursor (pass back as fromLine).
type LogSearchOutput struct {
	Body struct {
		Hits      []LogLineDTO `json:"hits"`
		NextLine  int64        `json:"nextLine,omitempty"`
		Exhausted bool         `json:"exhausted"`
	}
}

// TaskLogSearchInput captures GET .../tasks/{taskId}/logs/search: a full-text
// grep across a task's recent executions. The daemon greps each run's
// live/recent on-disk log; archived (rotated/uploaded) runs and executions on
// offline runners are not searchable and are skipped. cursor is an opaque
// continuation token returned by a previous call.
type TaskLogSearchInput struct {
	OrgID         string `path:"orgId"`
	TaskID        string `path:"taskId"`
	Q             string `query:"q" minLength:"1" maxLength:"1024" doc:"Substring (or RE2 regex when regex=true) to search for"`
	Regex         bool   `query:"regex" doc:"Treat q as an RE2 regular expression"`
	CaseSensitive bool   `query:"case" doc:"Match case-sensitively (default is case-insensitive)"`
	Limit         int64  `query:"limit" minimum:"1" maximum:"1000" doc:"Max hits to return (default 200)"`
	Cursor        string `query:"cursor" doc:"Opaque continuation token returned by a previous call"`
}

// TaskLogSearchHitDTO is one match across the task's executions, carrying the
// owning executionId so the dashboard can deep-link to that execution's log.
type TaskLogSearchHitDTO struct {
	ExecutionID string `json:"runId"`
	RunnerID    string `json:"runnerId"`
	TaskCounter int64  `json:"taskCounter" doc:"The run's number within its task, shown as #n"`
	N           int64  `json:"n" doc:"Absolute line index within the run"`
	Ts          int64  `json:"ts,omitempty" doc:"Unix milliseconds; 0 if unavailable"`
	Stream      string `json:"stream" enum:"stdout,stderr,system"`
	Text        string `json:"text"`
	Truncated   bool   `json:"truncated,omitempty" doc:"Set when text was cut off at 4 KiB"`
}

// TaskLogSearchOutput aggregates hits newest-execution-first. nextCursor is
// empty when the scan is exhausted. scannedRuns counts executions whose
// log was actually grepped (online runners), not those skipped as offline.
type TaskLogSearchOutput struct {
	Body struct {
		Hits              []TaskLogSearchHitDTO `json:"hits"`
		NextCursor        string                `json:"nextCursor,omitempty"`
		Exhausted         bool                  `json:"exhausted"`
		ScannedExecutions int                   `json:"scannedRuns"`
	}
}

// NameActors fills the user names of dto's actor ids. A failed lookup only
// costs the names; users nil skips it.
func NameActors(ctx context.Context, users core.UserNamer, dto *RunDTO) {
	if users == nil || (dto.TriggeredByUserID == "" && dto.StoppedByUserID == "") {
		return
	}
	names, err := users.UserNames(ctx, []string{dto.TriggeredByUserID, dto.StoppedByUserID})
	if err != nil {
		return
	}
	dto.TriggeredByUserName = names[dto.TriggeredByUserID]
	dto.StoppedByUserName = names[dto.StoppedByUserID]
}
