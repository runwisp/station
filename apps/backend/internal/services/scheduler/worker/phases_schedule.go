package worker

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
)

// seedNewSchedules computes the first next_run_at for enabled schedules that
// have never had one. It does not enqueue an execution, only the arrival of
// next_run_at (a future instant) makes the schedule fire on a later pass.
// more reports a full batch: an unseeded schedule is no wake candidate, so
// the caller must re-wake the org soon or the rest wait for whatever wake
// comes next (a day away for daily crons) and miss their first fires.
func (w *Worker) seedNewSchedules(ctx context.Context, orgID string, bundle OrgRepos, now time.Time) (more bool, err error) {
	scheds, err := bundle.Schedules.ListSchedulesNeedingInit(ctx, MaxDueSchedulesPerCycle)
	if err != nil {
		return false, fmt.Errorf("list needing init: %w", err)
	}
	for _, s := range scheds {
		next, err := w.cron.Next(s.Cron, s.Timezone, now)
		if err != nil {
			w.logger.Warn("worker: seed cron parse",
				"orgId", orgID, "scheduleId", s.ID, "cron", s.Cron, "err", err)
			// Park far out so a broken cron doesn't get re-listed every pass.
			next = now.Add(24 * time.Hour)
		} else if task, err := bundle.Tasks.GetTaskByID(ctx, s.TaskID); err != nil {
			// A jitter lookup failure must not block seeding: seed the exact
			// boundary now; the first fire's advance re-rolls the offset anyway.
			w.logger.Warn("worker: seed task fetch",
				"orgId", orgID, "scheduleId", s.ID, "taskId", s.TaskID, "err", err)
		} else {
			// Jitter the very first fire too: a batch of tasks created with the
			// same cron is exactly the coincident-fire case jitter exists for.
			next = w.applyJitter(task, next)
		}
		// CAS from NULL: rows==0 means a concurrent cycle seeded first - fine.
		if _, err := bundle.Schedules.AdvanceScheduleNextRunAt(ctx, s.ID, nil, next, now); err != nil {
			w.logger.Warn("worker: seed next_run_at",
				"orgId", orgID, "scheduleId", s.ID, "err", err)
		}
	}
	return len(scheds) >= MaxDueSchedulesPerCycle, nil
}

// fireDueSchedules turns each due schedule tick into exactly one pending
// execution, race-free even when two cycles process the same org at once (a
// cycle that overran its wake lease), via two idempotent steps:
//
//  1. Insert the pending row FIRST, keyed by the deterministic idempotency
//     key sched:{scheduleID}:{dueMs}. Two cycles firing the same tick collide
//     on the executions unique index; the loser sees core.ErrConflict and
//     treats the tick as fired.
//  2. Then CAS next_run_at forward from the due instant. rows==0 means a
//     concurrent cycle already advanced this tick (and, per step 1, also
//     inserted it).
//
// Insert-before-advance makes a crash between the steps re-fire the tick on
// the next pass, where the idempotency key dedups it: at-least-once attempt,
// exactly-once execution. Insert errors skip the advance so the tick is
// retried rather than silently lost.
func (w *Worker) fireDueSchedules(ctx context.Context, orgID string, bundle OrgRepos, now time.Time) error {
	scheds, err := bundle.Schedules.ListDueSchedules(ctx, now, MaxDueSchedulesPerCycle)
	if err != nil {
		return fmt.Errorf("list due: %w", err)
	}
	for _, s := range scheds {
		if s.NextRunAt == nil {
			continue // defensive: ListDueSchedules filters NULL
		}
		next, err := w.cron.Next(s.Cron, s.Timezone, now)
		if err != nil {
			w.logger.Warn("worker: cron parse",
				"orgId", orgID, "scheduleId", s.ID, "cron", s.Cron, "err", err)
			// Reset next_run_at far out so we don't busy-loop on a broken cron.
			_, _ = bundle.Schedules.AdvanceScheduleNextRunAt(ctx, s.ID, s.NextRunAt, now.Add(24*time.Hour), now)
			continue
		}
		task, err := bundle.Tasks.GetTaskByID(ctx, s.TaskID)
		if err != nil {
			w.logger.Warn("worker: task fetch",
				"orgId", orgID, "scheduleId", s.ID, "taskId", s.TaskID, "err", err)
			continue
		}
		runner, err := bundle.Runners.GetRunnerByID(ctx, task.RunnerID)
		if err != nil {
			w.logger.Warn("worker: runner fetch",
				"orgId", orgID, "scheduleId", s.ID, "runnerId", task.RunnerID, "err", err)
			continue
		}
		// Missed-tick catch-up: in steady state this is the one due tick; a
		// backlog (the scheduler or a needed runner was down) is shaped by the
		// task's catch_up policy. Its ticks insert, then a single advance to
		// cron.Next(now) collapses whatever remains of the backlog. Insert
		// errors stop the advance so the unfired ticks retry next pass
		// (idempotency dedups the already-inserted ones).
		fired := true
		for _, tick := range w.catchUpTicks(s, task, *s.NextRunAt, now) {
			if err := w.enqueueScheduled(ctx, orgID, bundle, s, task, runner, scheduleIdemKey(s.ID, tick), tick, now); err != nil {
				w.logger.Error("worker: enqueue scheduled",
					"orgId", orgID, "scheduleId", s.ID, "err", err)
				fired = false
				break // do not advance - retry this tick next pass
			}
		}
		if !fired {
			continue
		}
		// Fold the per-task jitter offset into the persisted next_run_at so it
		// survives restart and naturally flows into the org's wake score.
		next = w.applyJitter(task, next)
		if _, err := bundle.Schedules.AdvanceScheduleNextRunAt(ctx, s.ID, s.NextRunAt, next, now); err != nil {
			w.logger.Warn("worker: advance next_run_at",
				"orgId", orgID, "scheduleId", s.ID, "err", err)
		}
	}
	return nil
}

// DefaultMaxCatchUpRuns caps catch_up=all backlogs when the task sets no
// explicit max_catch_up_runs. Mirrors the daemon's config default, as
// platform/cron mirrors its cron grammar and DST handling, so a task fires
// the same ticks whether the daemon or station schedules it.
const DefaultMaxCatchUpRuns = 100

// catchUpTicks decides which ticks a due schedule inserts a run for, oldest
// first, applying the task's missed-cron-tick policy. In steady state the
// worker fires within one interval of next_run_at, so exactly one tick is due
// and the policy never applies (just due). A backlog (more than one tick in
// [due, now]) is shaped by the policy: skip drops it, latest collapses it to
// one run (keyed by due), all fires one run per missed tick capped at
// maxCatchUpRuns, dropping the oldest. This is the station analog of the
// daemon's RunMissedTickCatchUp.
//
// Safe under concurrent cycles: both read the same due instant from the row
// and converge on the same ticks up to a one-tick now-boundary difference,
// the same window the per-tick idempotency key already tolerates.
func (w *Worker) catchUpTicks(s domain.Schedule, task domain.Task, due, now time.Time) []time.Time {
	// One cron.Next call decides backlog-or-not: if the tick after `due` is
	// itself still due (<= now), at least two ticks have accumulated.
	secondTick, err := w.cron.Next(s.Cron, s.Timezone, due)
	if err != nil || secondTick.After(now) {
		// err: cron was validated by the caller, so this is defensive, never
		// drop the tick. Otherwise: a single due tick, policy does not apply.
		return []time.Time{due}
	}
	switch task.CatchUp {
	case domain.MissedRunSkip:
		return nil
	case domain.MissedRunAll:
		return w.newestDueTicks(s, due, now, maxCatchUpRuns(task))
	default: // latest (and unset): collapse the backlog to a single run
		return []time.Time{due}
	}
}

// newestDueTicks returns the newest limit cron ticks in [due, now], oldest
// first (due is itself a tick). It looks back from now over doubling windows
// until one holds limit ticks or reaches due, so a long backlog costs about
// 2*limit cron evaluations, not one per missed tick.
func (w *Worker) newestDueTicks(s domain.Schedule, due, now time.Time, limit int) []time.Time {
	for window := time.Minute; ; window *= 2 {
		start := now.Add(-window)
		var ticks []time.Time
		tick, err := w.cron.Next(s.Cron, s.Timezone, start)
		if !start.After(due) {
			tick, err = due, nil
		}
		for err == nil && !tick.After(now) {
			ticks = append(ticks, tick)
			nxt, nerr := w.cron.Next(s.Cron, s.Timezone, tick)
			if !nxt.After(tick) {
				break // malformed/zero (defensive)
			}
			tick, err = nxt, nerr
		}
		if len(ticks) >= limit || !start.After(due) {
			return ticks[max(len(ticks)-limit, 0):]
		}
	}
}

func maxCatchUpRuns(task domain.Task) int {
	if task.MaxCatchUpRuns != nil && *task.MaxCatchUpRuns > 0 {
		return min(*task.MaxCatchUpRuns, MaxCatchUpRunsCap)
	}
	return DefaultMaxCatchUpRuns
}

