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

