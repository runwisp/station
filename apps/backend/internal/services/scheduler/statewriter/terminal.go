package statewriter

// terminal.go holds the terminal-state apply path: the guarded terminal
// transition (finishTerminal), its two entry points (applyTerminal for a
// daemon-reported terminal update, handleDiagnostic for a fatal `error`
// frame), and the late log-archive attach for duplicate terminal frames.
// finishTerminal delegates the
// on-win retry insert, notification publish, and trigger fan-out to
// terminalize.RunPostEffects, shared with every other terminal path. The
// intermediate-state applies (ack/running/stopping) and the subscription /
// routing live in statewriter.go.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/logobject"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/services/scheduler/terminalize"
)

func (w *Writer) applyTerminal(ctx context.Context, ev msg.ExecutionUpdateEvent, _ time.Time) error {
	term := terminalize.Terminal{
		Status:     domain.ExecutionStatus(ev.Status),
		FinishedAt: timeOrNil(ev.FinishedAt),
		ExitCode:   ev.ExitCode,
		EndReason:  domain.EndReason(ev.EndReason),
		LogPath:    ev.LogPath,
		LogSize:    ev.LogSize,
		LogChunks:  ev.LogChunks,
		Report:     ev.TerminalReport,
		// The triggering event is already on the bus: no synthesized publish.
		Publish: false,
	}
	return w.finishTerminal(ctx, ev.OrgID, ev.ExecutionID, ev.RunnerID, term, true, nil)
}

// attachLogArchive sets log_path/log_size (and any still-missing run report)
// on an already-terminal row: the daemon's post-upload second terminal frame
// loses the guarded transition by design, so its archive coordinates land
// here instead of being dropped. Skipped when the frame has no logPath or
// the loaded row already has an archive (a streamed run's chunk prefix gets
// replaced); 0 rows is still normal (a competing attach landed between the
// read and the write).
func (w *Writer) attachLogArchive(ctx context.Context, execs ExecutionRepo, orgID string, parent domain.Execution, term terminalize.Terminal) error {
	if term.LogPath == "" || (parent.LogPath != nil && !logobject.IsChunkPrefix(*parent.LogPath)) {
		return nil
	}
	if !logobject.OwnsExecutionKey(orgID, parent.ID, term.LogPath) {
		w.logger.Warn("statewriter: dropping log path outside the execution's object key",
			"orgId", orgID, "executionId", parent.ID)
		return nil
	}
	rows, err := execs.AttachExecutionLogArchive(ctx, parent.ID, term.LogPath, term.LogSize, term.Report, w.clock.Now())
	if err != nil {
		return fmt.Errorf("attach log archive: %w", err)
	}
	if rows > 0 {
		w.logger.Debug("statewriter: log archive attached",
			"orgId", orgID, "executionId", parent.ID, "logPath", term.LogPath)
		w.dropChunks(ctx, orgID, parent, term)
		w.archiveLanded(orgID, parent.ID, term.LogPath)
	}
	return nil
}

// archiveLanded tells the log indexer that a write which just won attached
// logPath, if it is an archive the execution owns: every statement that
// attaches one commits its log index row with it. A streamed run left with
// only its chunk prefix is not indexed.
func (w *Writer) archiveLanded(orgID, executionID, logPath string) {
	if w.onArchive != nil && logPath != "" && !logobject.IsChunkPrefix(logPath) &&
		logobject.OwnsExecutionKey(orgID, executionID, logPath) {
		w.onArchive(orgID, executionID)
	}
}

// maxExactChunkDeletes caps how many chunk keys a delete command lists.
const maxExactChunkDeletes = 1000

// dropChunks deletes a streamed run's chunks once its archive replaced the
// chunk prefix the row held: by exact key when the runner said how many it
// uploaded, else the whole prefix (the delete lists it), as for an
// archive a runner recovered after a restart.
func (w *Writer) dropChunks(ctx context.Context, orgID string, parent domain.Execution, term terminalize.Terminal) {
	if term.LogPath == "" || parent.LogPath == nil || !logobject.IsChunkPrefix(*parent.LogPath) {
		return
	}
	keys := []string{*parent.LogPath}
	// Past one delete batch the prefix (one listing) beats a long exact list.
	if term.LogChunks != nil && *term.LogChunks > 0 && *term.LogChunks <= maxExactChunkDeletes {
		keys = make([]string, *term.LogChunks)
		for i := range keys {
			keys[i] = logobject.ChunkKey(orgID, parent.ID, i)
		}
	}
	if len(keys) == 0 {
		return
	}
	// Best-effort: a failed delete leaves the chunks behind as orphans.
	if err := w.archives.Delete(ctx, orgID, keys); err != nil {
		w.logger.Warn("statewriter: delete chunks", "orgId", orgID, "executionId", parent.ID, "err", err)
	}
}

// handleDiagnostic reacts to a daemon `error` frame forwarded by Hub.
// Connection-scoped frames (no executionId) are logged only, never a state
// flip. Execution-scoped frames land on the timeline; fatal ones terminalize
// the row (stopped/abandoned while stopping, err/rejected otherwise).
func (w *Writer) handleDiagnostic(ctx context.Context, ev msg.ExecutionDiagnosticEvent) error {
	if ev.OrgID == "" {
		return fmt.Errorf("statewriter: diagnostic missing org id")
	}
	if ev.ExecutionID == "" || ev.ExecutionID == "conn" {
		w.logger.Warn("daemon connection-scoped protocol error",
			"orgId", ev.OrgID, "runnerId", ev.RunnerID, "connId", ev.ConnectionID,
			"code", ev.Code, "message", ev.Message)
		return nil
	}

	detail := domain.EventDetail("code", ev.Code, "message", ev.Message)
	event := func(execs ExecutionRepo, ts time.Time) {
		terminalize.RecordEvent(ctx, w.logger, execs, ev.ExecutionID, ts, domain.ExecutionEventProtocolError, detail)
	}

	now := w.clock.Now()
	if !ev.Fatal {
		return w.withExecRepo(ctx, ev.OrgID, func(execs ExecutionRepo) error {
			event(execs, now)
			return nil
		})
	}

	term := terminalize.Terminal{
		Status:      domain.ExecutionStatusErr,
		EndReason:   domain.EndReasonRejected,
		EventDetail: fmt.Sprintf("%s: %s", ev.Code, ev.Message),
		// No update event exists on the bus for a rejection: synthesize one
		// so SSE viewers converge.
		Publish: true,
	}
	return w.finishTerminal(ctx, ev.OrgID, ev.ExecutionID, ev.RunnerID, term, false, func(parent domain.Execution, execs ExecutionRepo) terminalize.Terminal {
		event(execs, now)
		if parent.Status == domain.ExecutionStatusStopping {
			// The daemon couldn't execute the stop (typically
			// not_found): the run is simply gone.
			term.Status = domain.ExecutionStatusStopped
			term.EndReason = domain.EndReasonAbandoned
		}
		return term
	})
}

// finishTerminal opens the org repos, loads the row, applies the terminal
// transition through the exactly-once guard, and (only on winning) runs
// retry, trigger fan-out, and the wake bump. adjust (optional) sees the
// loaded row before the terminal write and may rewrite the Terminal.
// Returns whether this caller won the transition. runnerID is the runner
// the frame came from ("" unchecked): a frame for another runner's execution
// is dropped before anything is written, so a runner can never end (or
// attach a log to) a run it was not given. report marks the runner's own
// terminal report, which may correct the station's guess (correctLost);
// a fatal diagnostic never does.
//
// Every run reaches here at least four times: the daemon sends two terminal
// frames (status flip, then the post-upload logPath: intentional, see the
// AttachExecutionLogArchive query) and each arrives over both the best-effort
// update and the queued report. Once the loaded row is terminal the guarded
// UPDATE can only lose, so a duplicate skips it and only attaches the
// archive coordinates its frame may carry.
func (w *Writer) finishTerminal(ctx context.Context, orgID, executionID, runnerID string, term terminalize.Terminal, report bool, adjust func(parent domain.Execution, execs ExecutionRepo) terminalize.Terminal) error {
	r, closeFn, err := w.repos.OpenWriter(ctx, orgID)
	defer closeFn()
	if err != nil {
		return fmt.Errorf("open org db: %w", err)
	}
	execs, tasks, trs, inserter := r.Executions, r.Tasks, r.Triggers, r.Inserter

	parent, err := execs.GetExecutionByID(ctx, executionID)
	if err != nil {
		if errors.Is(err, core.ErrNotFound) {
			w.logger.Warn("statewriter: terminal for unknown execution",
				"orgId", orgID, "executionId", executionID, "status", term.Status)
			return nil
		}
		return fmt.Errorf("get parent: %w", err)
	}
	if !runnerMatches(parent, runnerID) {
		w.logger.Warn("statewriter: dropping terminal from a runner that does not own the execution",
			"orgId", orgID, "executionId", executionID, "runnerId", runnerID, "ownerRunnerId", parent.RunnerID)
		return nil
	}
	if adjust != nil {
		// Runs even for an already-terminal row: a fatal diagnostic's
		// protocol-error timeline entry is recorded whoever won.
		term = adjust(parent, execs)
	}
	// alreadyEnded handles a row someone else ended: the runner's report may
	// correct the station's guess, otherwise only the archive is attached.
	alreadyEnded := func(parent domain.Execution) error {
		if report && runnerID != "" && guessedEnd(parent, runnerID) {
			corrected, err := w.correctLost(ctx, execs, orgID, parent, term)
			if err != nil || corrected {
				return err
			}
		}
		return w.attachLogArchive(ctx, execs, orgID, parent, term)
	}
	if parent.Status.IsTerminal() {
		return alreadyEnded(parent)
	}

	// task backs the retry decision, the notification's TaskName and trigger
	// fan-out, so it is read BEFORE the terminal write: a DB error here returns
	// (and the frame is redelivered) while the row is still active, so the
	// retry delivery wins the transition and runs every post-effect. Read
	// after the write, the same error would leave a committed terminal row
	// whose redelivery loses the guard and skips them for good. A deleted task
	// (NotFound) degrades to a zero value: no retry, an empty task name.
	task, err := tasks.GetTaskByID(ctx, parent.TaskID)
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		return fmt.Errorf("get task: %w", err)
	}

	won, err := w.terminalizer.Apply(ctx, execs, orgID, parent, term)
	if err != nil {
		return fmt.Errorf("mark terminal: %w", err)
	}
	if !won {
		// A reconciler (or a concurrent copy of this frame) terminalized the
		// row between our read and the UPDATE; its win already ran the side
		// effects. Reload it: if the winner was the disconnect crash, this
		// report must still correct it, and the daemon won't resend it once
		// it is acked.
		w.logger.Debug("statewriter: terminal already applied",
			"orgId", orgID, "executionId", executionID, "status", term.Status)
		ended, err := execs.GetExecutionByID(ctx, executionID)
		if err != nil {
			return fmt.Errorf("reload after lost terminal race: %w", err)
		}
		return alreadyEnded(ended)
	}

	w.dropChunks(ctx, orgID, parent, term)
	w.archiveLanded(orgID, parent.ID, term.LogPath)
	now := w.clock.Now()

	// Retry, notification, and trigger fan-out are shared with every other
	// terminal path (worker timeouts, dispatch reap, disconnect crash): see
	// terminalize.RunPostEffects.
	w.terminalizer.RunPostEffects(ctx, terminalize.PostEffectsDeps{
		Tasks:    tasks,
		Triggers: trs,
		Execs:    execs,
		Inserter: inserter,
		Routes:   tasks,
	}, orgID, parent, task, term)

	// Bump wake so the worker re-evaluates pendings + concurrency room, and
	// nudge the worker so the freed slot dispatches immediately.
	if err := w.wake.Bump(ctx, orgID, now.UnixMilli()); err != nil {
		w.logger.Warn("statewriter: wake bump", "err", err)
	}
	if w.nudge != nil {
		w.nudge()
	}
	return nil
}
