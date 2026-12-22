package worker

import (
	"context"
	"fmt"
	"log/slog"
	"time"
)

// This file holds the small per-cycle support steps. The three heavy phases
// live alongside it, one concern per file:
//
//	phases_schedule.go   cron schedules → pending executions (seed / fire / catch-up)
//	phases_dispatch.go   pending executions → runners (liveness, offline defer)
//	phases_reconcile.go  ack/stop/run timeouts → re-dispatch or terminalize
//	phases_checkins.go   check-in machines past their deadline → missed
//
// processOrg in worker.go drives them in order.

// syncConcurrency reconciles the org's concurrency counters down to
// the DB truth (lower-only, except the first pass after boot, which also
// raises them; see memstate.ConcurrencyChecker.Sync for the race analysis) and
// refreshes their leak-backstop TTL. It reports whether any
// slot is still held, so processOrg can re-park within HeldSlotRewake; a
// failed count reports held, the conservative side.
func (w *Worker) syncConcurrency(ctx context.Context, orgID string, bundle OrgRepos) (bool, error) {
	runners, tasks, err := bundle.Executions.ActiveConcurrencyCounts(ctx)
	if err != nil {
		return true, fmt.Errorf("count active: %w", err)
	}
	held := false
	for _, m := range []map[string]int{runners, tasks} {
		for _, n := range m {
			held = held || n > 0
		}
	}
	return held, w.concurrency.Sync(ctx, orgID, runners, tasks)
}

func (w *Worker) nextWake(ctx context.Context, bundle OrgRepos, now, reconcileAt time.Time) (time.Time, error) {
	return EarliestWake(ctx, bundle, now, reconcileAt, w.logger)
}

// EarliestWake computes an org's next wake instant from its wake candidates,
// or FarFutureWake when it has none. It is exported as the single source of
// truth for which deadlines count, so any caller computing an org's wake agrees
// with the worker's per-cycle re-park (nextWake).
//
// reconcileAfter is the org's reconcile point (its first cycle + the
// disconnect grace, see memstate.FirstCycles). Run and ack deadlines are not acted on
// before it, so an earlier one counts as reconcileAfter, and a reconcileAfter
// still ahead is a candidate of its own: every org gets one timed wake at the
// end of its grace, even with nothing else due.
//
// A transient error on the candidate read must NOT silently drop a deadline:
// doing so lets a needed reap drift to the FarFutureWake idle horizon (and
// the seeder's add-if-missing won't pull an over-parked org back). Park short
// instead so the org is reclaimed in seconds and re-evaluated.
func EarliestWake(ctx context.Context, bundle OrgRepos, now, reconcileAfter time.Time, logger *slog.Logger) (time.Time, error) {
	if logger == nil {
		logger = slog.Default()
	}
	c, err := bundle.Executions.WakeCandidates(ctx)
	if err != nil {
		logger.Warn("worker: next-wake candidate query", "err", err)
		return now.Add(WakeRetry), nil
	}
	var purge *time.Time
	if c.OldestDeletedAt != nil {
		// purgeSoftDeleted's deadline: the oldest trashed row passes the grace.
		at := c.OldestDeletedAt.Add(SoftDeleteGrace)
		purge = &at
	}
	for _, t := range []**time.Time{&c.RunTimeout, &c.AckDeadline} {
		if *t != nil && (*t).Before(reconcileAfter) {
			*t = &reconcileAfter
		}
	}
	best := now.Add(FarFutureWake)
	if reconcileAfter.After(now) {
		best = reconcileAfter
	}
	for _, t := range []*time.Time{c.NextRunAt, c.DispatchAfter, c.RunTimeout, c.AckDeadline, purge, c.CheckinDue} {
		if t != nil && t.Before(best) {
			best = *t
		}
	}
	if floor := now.Add(MinRewake); best.Before(floor) {
		best = floor
	}
	return best, nil
}
