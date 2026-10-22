package worker

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/services/scheduler/dispatch"
	"github.com/runwisp/station-backend/internal/services/scheduler/offlinebackoff"
)

func (w *Worker) dispatchPendings(ctx context.Context, orgID string, bundle OrgRepos, now time.Time) error {
	pendings, err := bundle.Executions.ListPendingDue(ctx, now, MaxPendingsPerCycle)
	if err != nil {
		return fmt.Errorf("list pending due: %w", err)
	}
	// onlineCache memoizes one registry lookup per runner for the cycle. An
	// offline runner's whole backlog shares that runner, so this collapses N
	// liveness reads to one. offlineRunners is the set whose non-exhausted
	// pendings are bulk-deferred after the loop: a single UPDATE per runner
	// instead of one IncrementDispatchAttempts + one execution_events insert
	// per pending per wake, which an offline runner with a large queue would
	// otherwise generate. taskCache/runnerCache dedupe the joins.
	onlineCache := map[string]bool{}
	offlineRunners := map[string]bool{}
	taskCache := map[string]domain.Task{}
	runnerCache := map[string]domain.Runner{}
	orgLogStorage := sync.OnceValue(func() domain.LogStorage { return w.orgLogStorage(ctx, orgID, bundle) })
	for _, exec := range pendings {
		online, ok := onlineCache[exec.RunnerID]
		if !ok {
			conns, err := w.dispatcher.ConnsFor(ctx, orgID, exec.RunnerID)
			if err != nil {
				w.logger.Warn("worker: dispatch liveness",
					"executionId", exec.ID, "runnerId", exec.RunnerID, "err", err)
				continue
			}
			online = len(conns) > 0
			onlineCache[exec.RunnerID] = online
		}
		task, ok := taskCache[exec.TaskID]
		if !ok {
			t, err := bundle.Tasks.GetTaskByID(ctx, exec.TaskID)
			if err != nil {
				w.logger.Warn("worker: dispatch task fetch", "executionId", exec.ID, "err", err)
				continue
			}
			task = t
			if task.LogStorage == "" {
				task.LogStorage = orgLogStorage()
			}
			taskCache[exec.TaskID] = task
		}
		// Offline + below the reap threshold: defer in bulk after the loop and
		// do no per-row work beyond the (cached) task join, since the bulk
		// UPDATE keys off runner_id alone. Exhausted rows fall through to Decide,
		// whose reap branch terminalizes them, and so do rows of a task that can
		// no longer start runs, which Decide ends as skipped whether or not the
		// runner is online.
		if !online && exec.DispatchAttempts < offlinebackoff.MaxAttempts && task.MayStart(exec) {
			offlineRunners[exec.RunnerID] = true
			continue
		}
		runner, ok := runnerCache[exec.RunnerID]
		if !ok {
			r, err := bundle.Runners.GetRunnerByID(ctx, exec.RunnerID)
			if err != nil {
				w.logger.Warn("worker: dispatch runner fetch", "executionId", exec.ID, "err", err)
				continue
			}
			runner = r
			runnerCache[exec.RunnerID] = runner
		}
		decision, err := w.dispatcher.Decide(ctx, bundle.Executions, bundle.Inserter, orgID, exec, task, runner,
			dispatch.PostEffectsRepos{Tasks: bundle.Tasks, Triggers: bundle.Triggers, Routes: bundle.Routes})
		if w.metrics != nil {
			w.metrics.ExecutionsDispatch.WithLabelValues(decision.String()).Inc()
		}
		if err != nil {
			w.logger.Error("worker: decide", "executionId", exec.ID, "decision", decision, "err", err)
		}
	}
	// One bulk UPDATE per offline runner defers its ENTIRE due backlog, incl.
	// rows beyond MaxPendingsPerCycle that never entered the listed window, so
	// a >256 offline queue doesn't re-wake repeatedly to drain 256 at a
	// time. Summed rows-affected feeds the single per-cycle INFO line and the
	// defer-offline dispatch metric.
	var deferred int64
	for runnerID := range offlineRunners {
		n, err := bundle.Executions.DeferOfflinePendingByRunner(ctx, runnerID, now, offlinebackoff.MaxAttempts)
		if err != nil {
			w.logger.Warn("worker: bulk defer offline", "orgId", orgID, "runnerId", runnerID, "err", err)
			continue
		}
		deferred += n
	}
	if deferred > 0 {
		if w.metrics != nil {
			w.metrics.ExecutionsDispatch.WithLabelValues(dispatch.DecisionDeferOffline.String()).Add(float64(deferred))
		}
		w.logger.Info("dispatch deferred pending executions (offline runner)",
			"orgId", orgID, "count", deferred)
	}
	return nil
}
