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

