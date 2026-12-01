package worker

import (
	"cmp"
	"context"
	"fmt"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/services/scheduler/terminalize"
)

// reconcileUnconfirmed sweeps rows whose ack/stop deadline lapsed:
// unacked `dispatched` rows are re-published (fresh registry lookup: this
// is the authoritative recovery for stale connections) until the
// re-dispatch budget runs out, then terminalized err/dispatch-timeout;
// `stopping` rows whose daemon never reported a terminal state are
// terminalized stopped/abandoned.
func (w *Worker) reconcileUnconfirmed(ctx context.Context, orgID string, bundle OrgRepos, now time.Time) error {
	expired, err := bundle.Executions.ListAckExpired(ctx, now, MaxExpiredPerCycle)
	if err != nil {
		return fmt.Errorf("list ack expired: %w", err)
	}
	for _, exec := range expired {
		switch exec.Status {
		case domain.ExecutionStatusStopping:
			term := terminalize.Terminal{
				Status:      domain.ExecutionStatusStopped,
				EndReason:   domain.EndReasonAbandoned,
				EventDetail: "daemon never confirmed the stop",
				Publish:     true,
			}
			won, err := w.terminalizer.Apply(ctx, bundle.Executions, orgID, exec, term)
			if err != nil {
				w.logger.Warn("worker: stop-timeout terminalize", "executionId", exec.ID, "err", err)
				continue
			}
			if won {
				w.logger.Warn("execution stopped after stop timeout",
					"orgId", orgID, "executionId", exec.ID)
				w.runPostEffects(ctx, bundle, orgID, exec, term)
			}
		case domain.ExecutionStatusDispatched:
			if exec.AckAttempts < w.maxAckRedispatch {
				task, runner, ok := w.lookupTaskRunner(ctx, bundle, exec)
				if ok {
					task.LogStorage = cmp.Or(task.LogStorage, w.orgLogStorage(ctx, orgID, bundle))
					redispatched, err := w.dispatcher.RedispatchUnacked(ctx, bundle.Executions, orgID, exec, task, runner)
					if err != nil {
						w.logger.Warn("worker: redispatch", "executionId", exec.ID, "err", err)
						continue
					}
					if redispatched {
						continue
					}
					// No live connection of the row's install: the daemon
					// dropped with the dispatch in flight and may have
					// started it.
					if w.awaitReconnect(ctx, bundle, orgID, exec, now) {
						continue
					}
				}
			}
			term := terminalize.Terminal{
				Status:      domain.ExecutionStatusErr,
				EndReason:   domain.EndReasonDispatchTimeout,
				EventDetail: fmt.Sprintf("runner never acknowledged the dispatch (%d attempts)", exec.AckAttempts+1),
				Publish:     true,
			}
			won, err := w.terminalizer.Apply(ctx, bundle.Executions, orgID, exec, term)
			if err != nil {
				w.logger.Warn("worker: ack-timeout terminalize", "executionId", exec.ID, "err", err)
				continue
			}
			if won {
				w.logger.Warn("execution terminalized after ack timeout",
					"orgId", orgID, "executionId", exec.ID, "ackAttempts", exec.AckAttempts)
				w.runPostEffects(ctx, bundle, orgID, exec, term)
			}
		}
	}
	return nil
}

// awaitReconnect re-arms the ack deadline of a dispatched row whose daemon
// install has no live connection (other installs of the runner may) to the
// end of the disconnect grace, on the same (dead)
// connection, spending one redispatch attempt. Ending it err/dispatch-timeout
// now would be final: a daemon back within the grace that did start the run
// could not correct it, and the retry would run the task a second time. By the
// new deadline the daemon has either come back (its connection adopts the row,
// and the next sweep re-sends to it) or the disconnect reconcile has crashed
// the row connection-lost, a guess a later report still corrects. Reports
// false (terminalize now) without a grace or a connection to wait for.
func (w *Worker) awaitReconnect(ctx context.Context, bundle OrgRepos, orgID string, exec domain.Execution, now time.Time) bool {
	if w.disconnectGrace <= 0 || exec.RunnerConnectionID == nil {
		return false
	}
	rows, err := bundle.Executions.MarkExecutionRedispatched(ctx, exec.ID, *exec.RunnerConnectionID,
		exec.RunnerConnectionFingerprint, now.Add(w.disconnectGrace), now)
	if err != nil {
		w.logger.Warn("worker: re-arm ack deadline", "executionId", exec.ID, "err", err)
		return false
	}
	if rows > 0 {
		w.logger.Info("worker: unacked dispatch waits for its runner to reconnect",
			"orgId", orgID, "executionId", exec.ID, "ackAttempt", exec.AckAttempts+1)
	}
	return true // rows == 0: acked, started or ended meanwhile
}

// lookupTaskRunner fetches the task+runner pair needed to rebuild a dispatch
// cmd. Missing rows WARN-log and report !ok so the caller terminalizes.
// orgLogStorage reads the org's log storage setting for dispatch ("" = the
// deployment default). A failed read falls back to the default too: logging
// beats blocking the dispatch.
func (w *Worker) orgLogStorage(ctx context.Context, orgID string, bundle OrgRepos) domain.LogStorage {
	if bundle.Settings == nil {
		return ""
	}
	mode, err := bundle.Settings.GetOrgLogStorage(ctx)
	if err != nil {
		w.logger.Warn("worker: org log storage read", "orgId", orgID, "err", err)
		return ""
	}
	return mode
}

func (w *Worker) lookupTaskRunner(ctx context.Context, bundle OrgRepos, exec domain.Execution) (domain.Task, domain.Runner, bool) {
	task, err := bundle.Tasks.GetTaskByID(ctx, exec.TaskID)
	if err != nil {
		w.logger.Warn("worker: sweep task fetch", "executionId", exec.ID, "err", err)
		return domain.Task{}, domain.Runner{}, false
	}
	runner, err := bundle.Runners.GetRunnerByID(ctx, exec.RunnerID)
	if err != nil {
		w.logger.Warn("worker: sweep runner fetch", "executionId", exec.ID, "err", err)
		return domain.Task{}, domain.Runner{}, false
	}
	return task, runner, true
}

func (w *Worker) reapExpired(ctx context.Context, orgID string, bundle OrgRepos, now time.Time) error {
	expired, err := bundle.Executions.ListRunningExpired(ctx, now, MaxExpiredPerCycle)
	if err != nil {
		return fmt.Errorf("list expired: %w", err)
	}
	for _, exec := range expired {
		term := terminalize.Terminal{
			Status:    domain.ExecutionStatusCrashed,
			EndReason: domain.EndReasonTimeout,
			EventKind: domain.ExecutionEventTimedOut,
			Publish:   true,
		}
		won, err := w.terminalizer.Apply(ctx, bundle.Executions, orgID, exec, term)
		if err != nil {
			w.logger.Warn("worker: mark expired", "executionId", exec.ID, "err", err)
			continue
		}
		if !won {
			continue
		}
		w.runPostEffects(ctx, bundle, orgID, exec, term)
	}
	return nil
}

// purgeSoftDeleted hard-deletes soft-deleted executions (retention-evicted
// or user-trashed alike: one unified trash) past SoftDeleteGrace, deleting
// their log archives first. Errors WARN-log and the cycle continues; the next
// cycle's pass picks up anything missed, archives included.
//
// Returns retry=true when past-grace rows may remain: the batch hit
// MaxExpiredPerCycle, or the delete failed. Their purge deadline (the
// EarliestWake candidate) is then already past, so nextWake would floor at
// MinRewake; processOrg parks at WakeRetry instead, pacing a large backlog
// (or a persistently failing delete) at one batch per WakeRetry, not per
// second.
func (w *Worker) purgeSoftDeleted(ctx context.Context, orgID string, bundle OrgRepos, now time.Time) (retry bool) {
	cutoff := now.Add(-SoftDeleteGrace).UnixMilli()
	ids, paths, err := bundle.Executions.ListExpiredSoftDeleted(ctx, cutoff, MaxExpiredPerCycle)
	if err != nil {
		w.logger.Warn("worker: list soft-deleted", "orgId", orgID, "err", err)
		return true
	}
	if len(ids) == 0 {
		return false
	}
	retry = len(ids) >= MaxExpiredPerCycle
	if retry {
		w.logger.Warn("worker: purge soft-deleted capped, more may remain",
			"orgId", orgID, "count", len(ids))
	}
	// Archives first: the rows are the only record of them, so a failed
	// delete keeps the rows for the next pass instead of orphaning the files.
	if err := w.archives.Delete(ctx, orgID, paths); err != nil {
		w.logger.Warn("worker: delete soft-deleted archives", "orgId", orgID, "count", len(paths), "err", err)
		return true
	}
	if err := bundle.Executions.HardDeleteExecutionsByIDs(ctx, ids, cutoff); err != nil {
		w.logger.Warn("worker: purge soft-deleted", "orgId", orgID, "err", err)
		return true
	}
	// The runs' log index rows went with them: have the index repack the
	// shards that lost too many.
	w.logIndexCheck(orgID)
	return retry
}

// runPostEffects fetches the parent's task (best-effort: a lookup failure
// degrades to a zero value rather than losing the notification and trigger
// fan-out entirely) and runs terminalize.RunPostEffects: retry insert,
// notification-raised publish, and trigger fan-out. Shared by every worker
// terminal path (stop timeout, ack timeout, run timeout) so they retry and
// notify identically to the daemon-reported path.
func (w *Worker) runPostEffects(ctx context.Context, bundle OrgRepos, orgID string, exec domain.Execution, term terminalize.Terminal) {
	task, err := bundle.Tasks.GetTaskByID(ctx, exec.TaskID)
	if err != nil {
		w.logger.Warn("worker: post-effects task fetch", "executionId", exec.ID, "err", err)
		task = domain.Task{}
	}
	w.terminalizer.RunPostEffects(ctx, terminalize.PostEffectsDeps{
		Tasks:    bundle.Tasks,
		Triggers: bundle.Triggers,
		Execs:    bundle.Executions,
		Inserter: bundle.Inserter,
		Routes:   bundle.Routes,
	}, orgID, exec, task, term)
}

// purgeTrashedTasks hard-deletes tasks their runner's runwisp.toml dropped
// once they have sat in the trash past SoftDeleteGrace, deleting their runs'
// log archives first (the cascade drops the only record of them). Same
// retry contract as purgeSoftDeleted, whose wake candidate covers both.
func (w *Worker) purgeTrashedTasks(ctx context.Context, orgID string, bundle OrgRepos, now time.Time) (retry bool) {
	cutoff := now.Add(-SoftDeleteGrace).UnixMilli()
	ids, paths, err := bundle.Tasks.ListExpiredTrashedTasks(ctx, cutoff, MaxExpiredPerCycle)
	if err != nil {
		w.logger.Warn("worker: list trashed tasks", "orgId", orgID, "err", err)
		return true
	}
	if len(ids) == 0 {
		return false
	}
	if err := w.archives.Delete(ctx, orgID, paths); err != nil {
		w.logger.Warn("worker: delete trashed tasks' archives", "orgId", orgID, "count", len(paths), "err", err)
		return true
	}
	if err := bundle.Tasks.HardDeleteTrashedTasks(ctx, ids, cutoff); err != nil {
		w.logger.Warn("worker: purge trashed tasks", "orgId", orgID, "err", err)
		return true
	}
	w.logIndexCheck(orgID)
	return len(ids) >= MaxExpiredPerCycle
}
