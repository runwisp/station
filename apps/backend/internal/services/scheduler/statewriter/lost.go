package statewriter

// lost.go handles reports for a run the station already ended on a guess:
// crashed/connection-lost when its runner stayed away past the disconnect
// grace, stopped/abandoned when the runner never confirmed a stop. A runner
// that comes back and reports on the run proves the guess wrong, so it gives
// way: a running report cancels the retry a crash spawned, and the terminal
// report replaces the guess.

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/logobject"
	"github.com/runwisp/station-backend/internal/services/scheduler/terminalize"
)

// lostToDisconnect reports whether exec holds the disconnect consumer's
// crashed/connection-lost guess and runnerID (its own runner) may revise it.
func lostToDisconnect(exec domain.Execution, runnerID string) bool {
	return runnerMatches(exec, runnerID) && exec.EndedOnDisconnect()
}

// guessedEnd reports whether exec holds one of the station's guesses at how
// a run ended (lostToDisconnect, or a stop its runner never confirmed) that
// runnerID may correct with its own report.
func guessedEnd(exec domain.Execution, runnerID string) bool {
	return lostToDisconnect(exec, runnerID) || (runnerMatches(exec, runnerID) &&
		exec.Status == domain.ExecutionStatusStopped && exec.EndReason != nil && *exec.EndReason == domain.EndReasonAbandoned)
}

// zombieCancelIfResurrected handles a running report for a row that lost the
// guarded transition. If the row holds the connection-lost guess, the run was
// never dead: the row stays crashed until the runner's terminal report
// corrects it (correctLost), but the retry the crash spawned must not run, or
// the task executes twice at once.
//
// connID is the connection the report came by (set on the queued copy). A
// report from the very connection the station gave up on was sent before it
// died and only delivered late (a backed-up report queue): it proves nothing
// about the run now, and cancelling the retry would leave the task unrun.
func (w *Writer) zombieCancelIfResurrected(ctx context.Context, execs ExecutionRepo, orgID, executionID, runnerID, connID string, now time.Time) error {
	parent, err := execs.GetExecutionByID(ctx, executionID)
	if err != nil {
		if errors.Is(err, core.ErrNotFound) {
			return nil
		}
		return fmt.Errorf("load row: %w", err)
	}
	// A genuine daemon-reported crash/timeout/stop is final and spawned no
	// live run.
	if !lostToDisconnect(parent, runnerID) {
		return nil
	}
	if connID != "" && parent.RunnerConnectionID != nil && *parent.RunnerConnectionID == connID {
		return nil
	}
	return w.terminalizer.SupersedeRetry(ctx, execs, orgID, executionID, now)
}

// correctLost replaces the guess on parent (guessedEnd) with the runner's
// terminal report and records a "corrected" timeline entry naming both, so
// the user sees why the run now reads otherwise. The guess's side effects
// (an alert, failure triggers) already happened and are not undone or
// repeated; only a retry still pending is cancelled. Returns false when
// the guarded UPDATE lost (another copy of the frame corrected it first).
func (w *Writer) correctLost(ctx context.Context, execs ExecutionRepo, orgID string, parent domain.Execution, term terminalize.Terminal) (bool, error) {
	if term.LogPath != "" && !logobject.OwnsExecutionKey(orgID, parent.ID, term.LogPath) {
		w.logger.Warn("statewriter: dropping log path outside the execution's object key",
			"orgId", orgID, "executionId", parent.ID)
		term.LogPath, term.LogSize = "", 0
	}
	now := w.clock.Now()
	finished := term.FinishedAt
	if finished == nil {
		finished = &now
	}
	var endReason *domain.EndReason
	if term.EndReason != "" {
		endReason = &term.EndReason
	}
	var logPath *string
	if term.LogPath != "" {
		logPath = &term.LogPath
	}
	var logSize *int64
	if term.LogSize > 0 {
		logSize = &term.LogSize
	}
	rows, err := execs.CorrectLostExecution(ctx, parent.ID, term.Status, finished, term.ExitCode, endReason, logPath, logSize, term.Report, now)
	if err != nil {
		return false, fmt.Errorf("correct lost run: %w", err)
	}
	if rows == 0 {
		return false, nil
	}
	exitCode := ""
	if term.ExitCode != nil {
		exitCode = strconv.Itoa(*term.ExitCode)
	}
	terminalize.RecordEvent(ctx, w.logger, execs, parent.ID, now, domain.ExecutionEventCorrected,
		domain.EventDetail(
			"fromStatus", string(parent.Status),
			"fromEndReason", string(*parent.EndReason),
			"status", string(term.Status),
			"endReason", string(term.EndReason),
			"exitCode", exitCode))
	if err := w.terminalizer.SupersedeRetry(ctx, execs, orgID, parent.ID, now); err != nil {
		w.logger.Warn("statewriter: supersede retry of corrected run", "orgId", orgID, "executionId", parent.ID, "err", err)
	}
	w.dropChunks(ctx, orgID, parent, term)
	w.archiveLanded(orgID, parent.ID, term.LogPath)
	w.logger.Info("statewriter: runner reported a run marked connection-lost; corrected it",
		"orgId", orgID, "executionId", parent.ID, "status", term.Status)
	return true, nil
}

// stopLost handles a stop for a run the station ended crashed/connection-lost,
// which its runner may still be running. The row takes the stop's own guess,
// stopped/abandoned (the runner's report still corrects it), a retry the crash
// spawned is skipped, and the stop goes to the runner: now if it is connected,
// else when it reconnects listing the run (the inventory's resendStops).
func (w *Writer) stopLost(ctx context.Context, execs ExecutionRepo, orgID string, exec domain.Execution, now time.Time) error {
	rows, err := execs.StopLostExecution(ctx, exec.ID, now)
	if err != nil {
		return fmt.Errorf("stop lost run: %w", err)
	}
	if rows == 0 {
		return nil // the other copy of the stop intent got here first
	}
	terminalize.RecordEvent(ctx, w.logger, execs, exec.ID, now, domain.ExecutionEventTerminal,
		domain.EventDetail("status", string(domain.ExecutionStatusStopped),
			"endReason", string(domain.EndReasonAbandoned), "reason", "stopped after its runner disconnected"))
	if err := w.terminalizer.SupersedeRetry(ctx, execs, orgID, exec.ID, now); err != nil {
		w.logger.Warn("statewriter: skip retry of a stopped lost run", "orgId", orgID, "executionId", exec.ID, "err", err)
	}
	// The row's connection is gone; the router still delivers through the
	// runner's only connection. ponytail: with several daemons on the runner
	// the stop waits for the owner's next reconnect (inventory), since nothing
	// here knows which of them has the run.
	conn := ""
	if exec.RunnerConnectionID != nil {
		conn = *exec.RunnerConnectionID
	}
	w.terminalizer.ResendStop(ctx, execs, orgID, exec, conn, "sent to the runner that was running it")
	return nil
}
