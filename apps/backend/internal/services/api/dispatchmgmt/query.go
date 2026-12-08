package dispatchmgmt

// query.go holds the execution read use-cases (status, timeline, log
// download). They share the package's Repo, withRepo helper, and sentinel
// errors with the dispatch/stop write-path in service.go, so they live in the
// same package: splitting them into a separate package would only duplicate
// that scaffolding and force the handler's error map to check two packages.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/runwisp/station-backend/internal/platform/ptr"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/logobject"
	"github.com/runwisp/station-backend/internal/platform/pagecursor"
)

// LogDownloadGetTTL is the lifetime of the GET URL handed to the dashboard.
// Long enough for a browser to follow the 302 and start streaming, short
// enough that pasted/leaked URLs are not long-lived.
const LogDownloadGetTTL = 5 * time.Minute

// ExecutionStatus returns the current status of a single execution of
// runnerID; a run of another runner is core.ErrNotFound. Used by the SSE
// log-stream handler to short-circuit already-terminal executions before
// subscribing the daemon's live tail, and to refuse a stream whose path names
// a runner the run isn't on (the hub would ask that runner's daemon).
func (s *Service) ExecutionStatus(ctx context.Context, orgID, runnerID, executionID string) (domain.ExecutionStatus, error) {
	var status domain.ExecutionStatus
	if err := s.withRepo(ctx, orgID, func(repo Repo) error {
		exec, err := getExecution(ctx, repo, executionID)
		if err != nil {
			return err
		}
		if exec.RunnerID != runnerID {
			return core.ErrNotFound
		}
		status = exec.Status
		return nil
	}); err != nil {
		return "", err
	}
	return status, nil
}

// RunDaemon returns the connection and fingerprint the execution's row records
// for the daemon that ran it (core.RunDaemonReader), so a log request reaches
// the daemon holding the log rather than whichever one of the runner's
// daemons is newest.
func (s *Service) RunDaemon(ctx context.Context, orgID, executionID string) (connID, fingerprint string, err error) {
	err = s.withRepo(ctx, orgID, func(repo Repo) error {
		exec, gerr := getExecution(ctx, repo, executionID)
		if gerr != nil {
			return gerr
		}
		connID, fingerprint = ptr.Deref(exec.RunnerConnectionID), ptr.Deref(exec.RunnerConnectionFingerprint)
		return nil
	})
	return connID, fingerprint, err
}

// ExecutionTaskID returns the task of runnerID's execution, for scoped
// permission checks on run routes (see middleware.ExecutionTasks).
func (s *Service) ExecutionTaskID(ctx context.Context, orgID, runnerID, executionID string) (string, error) {
	var taskID string
	err := s.withRepo(ctx, orgID, func(repo Repo) error {
		exec, err := requireOwnedExecution(ctx, repo, runnerID, executionID)
		taskID = exec.TaskID
		return err
	})
	return taskID, err
}

// RunnerTaskID returns the id of the task ref names on runnerID (see
// resolveTask), for scoped permission checks on the dispatch route (see
// middleware.ExecutionTasks).
func (s *Service) RunnerTaskID(ctx context.Context, orgID, runnerID, ref string) (string, error) {
	var taskID string
	err := s.withRepo(ctx, orgID, func(repo Repo) error {
		t, err := resolveTask(ctx, repo, runnerID, ref)
		taskID = t.ID
		return err
	})
	return taskID, err
}

// resolveTask reads the task ref names: the task with that id, else
// runnerID's task with that name.
func resolveTask(ctx context.Context, repo Repo, runnerID, ref string) (domain.Task, error) {
	t, err := repo.GetTaskByID(ctx, ref)
	if errors.Is(err, core.ErrNotFound) {
		t, err = repo.GetTaskByRunnerName(ctx, runnerID, ref)
	}
	return t, err
}

// ExecutionEventsInput captures the route parameters for the timeline read.
type ExecutionEventsInput struct {
	OrgID       string
	RunnerID    string
	ExecutionID string
}

// ExecutionEvents returns the per-execution timeline (oldest-first) after
// validating the execution belongs to the runner: same ownership check as
// the other runner-scoped reads.
func (s *Service) ExecutionEvents(ctx context.Context, in ExecutionEventsInput) ([]domain.ExecutionEvent, error) {
	var events []domain.ExecutionEvent
	if err := s.withRepo(ctx, in.OrgID, func(repo Repo) error {
		exec, gerr := requireOwnedExecution(ctx, repo, in.RunnerID, in.ExecutionID)
		if gerr != nil {
			return gerr
		}
		evs, gerr := repo.ListExecutionEventsByExecution(ctx, in.ExecutionID)
		if gerr != nil {
			return gerr
		}
		events = withRowEvents(exec, evs)
		return nil
	}); err != nil {
		return nil, err
	}
	return events, nil
}

// withRowEvents adds the timeline entries the scheduler doesn't store
// because the execution row already records them: enqueued (created_at +
// trigger columns), daemon-acked (daemon_acked_at) and running (started_at).
// Synthesized ids are
// deterministic (executionID:kind) so the dashboard's keyed list is stable
// across refetches. The result keeps the stored order: ts, then id. On a
// same-millisecond tie the execution's ULID prefix sorts its synthesized
// entries before events minted after the row was created.
func withRowEvents(exec domain.Execution, stored []domain.ExecutionEvent) []domain.ExecutionEvent {
	out := stored
	add := func(kind domain.ExecutionEventKind, ts time.Time, detail string) {
		out = append(out, domain.ExecutionEvent{
			ID: exec.ID + ":" + string(kind), ExecutionID: exec.ID, TS: ts, Kind: kind, Detail: detail,
		})
	}
	add(domain.ExecutionEventEnqueued, exec.CreatedAt, domain.EventDetail(
		"triggeredBy", string(exec.TriggeredBy.Decode()),
		"retryOf", ptr.Deref(exec.RetryOfExecutionID),
		"triggeredByRun", ptr.Deref(exec.TriggeredByExecutionID),
	))
	if exec.DaemonAckedAt != nil {
		ts := *exec.DaemonAckedAt
		// When the running report beats the dispatch's ok result, it sets
		// daemon_acked_at as the implicit ack, stamped on Station receipt and
		// so just after the daemon-reported started_at. Clamp so the ack never
		// renders after the run started.
		if exec.StartedAt != nil && exec.StartedAt.Before(ts) {
			ts = *exec.StartedAt
		}
		add(domain.ExecutionEventDaemonAcked, ts, "")
	}
	if exec.StartedAt != nil {
		add(domain.ExecutionEventRunning, *exec.StartedAt, "")
	}
	slices.SortStableFunc(out, func(a, b domain.ExecutionEvent) int {
		if c := a.TS.Compare(b.TS); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// ListExecutions reads one page of the org's runs that f matches, across
// runners and tasks (f.RunnerID / f.TaskID optionally narrow it); total is
// set on the first page only. The zero-value filter (plus a Limit) is the
// newest-first read the dashboard overview uses.
func (s *Service) ListExecutions(ctx context.Context, orgID string, f domain.ExecutionListFilter) (execs []domain.Execution, more bool, total *int, err error) {
	err = s.withRepo(ctx, orgID, func(repo Repo) error {
		var err error
		execs, more, total, err = pagecursor.Read(f.Limit, f.After == nil,
			func(limit int) ([]domain.Execution, error) {
				f := f
				f.Limit = limit
				return repo.ListExecutions(ctx, f)
			},
			func(limit int) (int, error) { return repo.CountExecutionsFiltered(ctx, f, limit) })
		return err
	})
	if err != nil {
		err = fmt.Errorf("dispatchmgmt: list executions: %w", err)
	}
	return execs, more, total, err
}

// SummarizeExecutions returns the run-health rollup of the runs f keeps (a
// single aggregate read, no per-row fan-out), its outcome counts covering the
// last f.Window and its hours the last domain.ExecutionSummaryHours.
func (s *Service) SummarizeExecutions(ctx context.Context, orgID string, f domain.ExecutionSummaryFilter) (domain.ExecutionSummary, error) {
	now := s.clock.Now()
	first := now.UTC().Truncate(time.Hour).Add(-(domain.ExecutionSummaryHours - 1) * time.Hour)
	var out domain.ExecutionSummary
	if err := s.withRepo(ctx, orgID, func(repo Repo) error {
		summary, err := repo.SummarizeExecutions(ctx, now.Add(-f.Window), f)
		if err != nil {
			return err
		}
		counted, err := repo.CountExecutionsByHour(ctx, first, f)
		if err != nil {
			return err
		}
		summary.Hours = fillHours(first, counted)
		out = summary
		return nil
	}); err != nil {
		return domain.ExecutionSummary{}, fmt.Errorf("dispatchmgmt: summarize executions: %w", err)
	}
	return out, nil
}

// fillHours lays the repo's sparse per-hour counts onto
// domain.ExecutionSummaryHours consecutive hours starting at first, zeros
// where no run landed. Counts outside the range (a clock-skewed started_at)
// are dropped.
func fillHours(first time.Time, counted []domain.ExecutionHour) []domain.ExecutionHour {
	hours := make([]domain.ExecutionHour, domain.ExecutionSummaryHours)
	for i := range hours {
		hours[i].Start = first.Add(time.Duration(i) * time.Hour)
	}
	for _, c := range counted {
		if i := int(c.Start.Sub(first) / time.Hour); c.Start.Compare(first) >= 0 && i < len(hours) {
			hours[i].Succeeded, hours[i].Failed, hours[i].Other = c.Succeeded, c.Failed, c.Other
		}
	}
	return hours
}

// LogDownloadInput captures the route parameters for a log download.
type LogDownloadInput struct {
	OrgID       string
	RunnerID    string
	ExecutionID string
}

// LogDownload validates ownership and returns a signed storage GET URL the
// caller redirects to. Only terminal executions with an archive resolve;
// everything else (including a streamed run left with only its chunks, see
// LogParts) surfaces ErrLogNotAvailable.
func (s *Service) LogDownload(ctx context.Context, in LogDownloadInput) (string, error) {
	if s.urlIssuer == nil {
		return "", fmt.Errorf("dispatchmgmt: url issuer not configured")
	}
	key, _, err := s.terminalLogPath(ctx, in)
	if err != nil {
		return "", err
	}
	if logobject.IsChunkPrefix(key) {
		return "", ErrLogNotAvailable
	}
	url, err := s.urlIssuer.PresignGetByKey(ctx, key, LogDownloadGetTTL)
	if err != nil {
		return "", fmt.Errorf("dispatchmgmt: presign get: %w", err)
	}
	return url, nil
}

// terminalLogPath validates ownership and returns the stored log_path of a
// terminal execution and the absolute line its archive starts at,
// ErrLogNotAvailable when it has none or still runs.
func (s *Service) terminalLogPath(ctx context.Context, in LogDownloadInput) (string, int64, error) {
	var exec domain.Execution
	if err := s.withRepo(ctx, in.OrgID, func(repo Repo) error {
		var err error
		exec, err = requireOwnedExecution(ctx, repo, in.RunnerID, in.ExecutionID)
		return err
	}); err != nil {
		return "", 0, err
	}
	if !exec.Status.IsTerminal() || exec.LogPath == nil || *exec.LogPath == "" {
		return "", 0, ErrLogNotAvailable
	}
	// log_path is normally the key the station issued and the daemon echoed,
	// but it is still a stored value this caller is about to sign a URL for.
	// Hold it to the execution's own namespace so a bad row can never resolve
	// to another organization's archive or chunk set.
	if !logobject.OwnsExecutionKey(in.OrgID, in.ExecutionID, *exec.LogPath) {
		return "", 0, ErrLogNotAvailable
	}
	return *exec.LogPath, exec.LogFirstLine, nil
}
