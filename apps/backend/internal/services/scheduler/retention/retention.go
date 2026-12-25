// Package retention is the scheduler-side execution-INSERT helper. It wraps
// the bare orgrepo.InsertExecutionPending call with the inline retention
// soft-delete (driven by the task's retention_runs / retention_interval
// columns, or the org's default run count when the task sets neither: the
// org's override, else the station-wide one). Soft-deleted rows keep their log archive and appear in the trash
// view until the worker's 7-day hard-delete sweep
// (internal/services/scheduler/worker.Worker.purge) reaps them, archives
// first. Restoring a
// retention-evicted row does not stick the way restoring a user-trashed row
// is: the same retention_runs cutoff re-evicts it on the task's next
// execution insert, so it only survives until that next fire (soon on a
// tight cron), not the full 7 days.
//
// The six INSERT paths in the scheduler all funnel through this package:
// cron-firing (worker), manual-dispatch (subscribers.handleEnqueue),
// trigger-chain (triggers.ExpandTerminal), retry (terminalize.maybeRetry),
// fan-out sibling (dispatch.fanOutSiblings) and a service run its daemon
// reported (statewriter, InsertService). Concentrating retention
// here means a new path can never silently bypass it. The first three also
// pass the task's queue cap (InsertCapped, queuecap.go).
package retention

import (
	"cmp"
	"context"
	"log/slog"
	"sync"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

// Repo is the per-org executions surface the Inserter uses.
type Repo interface {
	QueueCapRepo
	InsertExecutionPending(ctx context.Context, exec domain.Execution) (domain.Execution, error)
	InsertServiceExecution(ctx context.Context, exec domain.Execution) (bool, error)
	SoftDeleteByRetention(ctx context.Context, taskID string, keepN int, ageThresholdMs, nowMs int64) error
	GetOrgRetention(ctx context.Context) (domain.OrgRetention, error)
}

// Inserter wraps execution-INSERT with the inline retention soft-delete.
// Constructed per-org, though nothing here is currently org-specific beyond
// the orgID it threads through logging.
type Inserter struct {
	repo        Repo
	orgID       string
	defaultRuns int
	queueFull   *QueueFullAlert
	online      func(orgID, runnerID string) bool
	clock       timex.Clock
	logger      *slog.Logger

	// OnSkipped (optional) is told of a pending run the queue cap ended to make
	// room for a newer one, to start what it triggers.
	OnSkipped func(ctx context.Context, exec domain.Execution)

	// orgRuns is the org's default keep-N, read once on first need.
	orgRunsOnce sync.Once
	orgRuns     int
}

// New builds an Inserter for one org. defaultRuns is how many executions a
// task that sets no retention of its own keeps (RUNWISP_RETENTION_RUNS) when
// the org doesn't override it; 0 keeps them all. queueFull (nil-safe) raises run.queue_full when
// InsertCapped drops a row. online says whether a runner can start runs now, so
// that its free slots count for the queue cap; nil means it always can.
func New(repo Repo, orgID string, defaultRuns int, queueFull *QueueFullAlert, online func(orgID, runnerID string) bool, clock timex.Clock, logger *slog.Logger) *Inserter {
	logger = cmp.Or(logger, slog.Default())
	return &Inserter{
		repo:        repo,
		orgID:       orgID,
		defaultRuns: defaultRuns,
		queueFull:   queueFull,
		online:      online,
		clock:       clock,
		logger:      logger,
	}
}

// Insert writes a new pending execution, then soft-deletes older terminal
// rows for the same task per the task's retention rule. Soft-deleted rows
// stay in the trash view, restorable, until the worker's 7-day sweep
// hard-deletes them and purges their log archives.
//
// It also arms the row's run.late alert.
//
// Returns the inserted row. Soft-delete errors are logged and swallowed:
// retention is best-effort and the 7-day sweep is the backstop. The INSERT
// itself bubbles up errors so the caller can distinguish "row exists" from
// "retention couldn't run".
func (i *Inserter) Insert(ctx context.Context, exec domain.Execution, task domain.Task) (domain.Execution, error) {
	due := i.clock.Now()
	if exec.DispatchAfter != nil && exec.DispatchAfter.After(due) {
		due = *exec.DispatchAfter // a retry waiting out its backoff
	}
	alertAt := due.Add(domain.LateStartAfter)
	exec.AlertAt = &alertAt
	inserted, err := i.repo.InsertExecutionPending(ctx, exec)
	if err != nil {
		return domain.Execution{}, err
	}
	// No enqueued timeline write: the API synthesizes that entry from the
	// row's created_at + trigger columns (dispatchmgmt.withRowEvents).
	i.applyRetention(ctx, task)
	return inserted, nil
}

// InsertService records a service instance's run its daemon reported
// (InsertServiceExecution), applying the task's retention when it is new.
func (i *Inserter) InsertService(ctx context.Context, exec domain.Execution, task domain.Task) (bool, error) {
	inserted, err := i.repo.InsertServiceExecution(ctx, exec)
	if err != nil || !inserted {
		return false, err
	}
	i.applyRetention(ctx, task)
	return true, nil
}

// applyRetention soft-deletes the task's older terminal rows per its
// retention rule.
func (i *Inserter) applyRetention(ctx context.Context, task domain.Task) {
	// A task's own setting wins. An interval alone means "keep what's newer
	// than this": keepN 0 lifts the count limit so the age clamp decides. The
	// org default only covers a task that set neither knob.
	var ageMS int64
	var keepN int
	if task.RetentionInterval != nil && *task.RetentionInterval > 0 {
		ageMS = i.clock.Now().Add(-*task.RetentionInterval).UnixMilli()
	}
	switch {
	case task.RetentionRuns != nil:
		keepN = *task.RetentionRuns
	case ageMS == 0:
		keepN = i.orgDefaultRuns(ctx)
	}
	if keepN == 0 && ageMS == 0 {
		return
	}
	if err := i.repo.SoftDeleteByRetention(ctx, task.ID, keepN, ageMS, i.clock.Now().UnixMilli()); err != nil {
		i.logger.Warn("retention: soft-delete failed",
			"orgId", i.orgID, "taskId", task.ID, "err", err)
	}
}

// orgDefaultRuns is the keep-N for a task without its own retention: the
// org's override, else the station default. Read once per Inserter (one per
// org pass); a failed read falls back to the station default.
func (i *Inserter) orgDefaultRuns(ctx context.Context) int {
	i.orgRunsOnce.Do(func() {
		i.orgRuns = i.defaultRuns
		r, err := i.repo.GetOrgRetention(ctx)
		if err != nil {
			i.logger.Warn("retention: read org setting failed", "orgId", i.orgID, "err", err)
			return
		}
		if r.Runs != nil {
			i.orgRuns = *r.Runs
		}
	})
	return i.orgRuns
}
