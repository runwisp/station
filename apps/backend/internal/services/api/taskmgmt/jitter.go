package taskmgmt

import (
	"context"
	"fmt"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/cron"
	"github.com/runwisp/station-backend/internal/platform/ptr"
)

// shortenJitter pulls the task's next fires in after its jitter was lowered or
// removed. next_run_at already holds the old random delay, which would
// otherwise outlive the setting by one fire (up to 24 hours). A fire whose
// time has passed under the new limit is due now. Reports whether it moved any.
func shortenJitter(ctx context.Context, tx Repo, before, after domain.Task, now time.Time) (bool, error) {
	jitter := ptr.Deref(after.Jitter)
	if jitter >= ptr.Deref(before.Jitter) {
		return false, nil
	}
	schedules, err := tx.ListSchedulesByTaskID(ctx, after.ID)
	if err != nil {
		return false, fmt.Errorf("list schedules: %w", err)
	}
	moved := false
	for _, s := range schedules {
		if !s.Enabled || s.NextRunAt == nil || !s.NextRunAt.After(now) {
			continue
		}
		tick, ok := tickAtOrBefore(s, *s.NextRunAt, time.Duration(ptr.Deref(before.Jitter))*time.Millisecond)
		latest := tick.Add(time.Duration(jitter) * time.Millisecond)
		if !ok || !s.NextRunAt.After(latest) {
			continue
		}
		if latest.Before(now) {
			latest = now
		}
		s.NextRunAt, s.UpdatedAt = &latest, now
		if _, err := tx.UpdateSchedule(ctx, s); err != nil {
			return false, fmt.Errorf("move next run: %w", err)
		}
		moved = true
	}
	return moved, nil
}

// tickAtOrBefore is the schedule's last tick up to at and no more than within
// before it. It looks back over doubling windows, so a schedule ticking every
// second costs a few cron evaluations, not one per tick of the window.
func tickAtOrBefore(s domain.Schedule, at time.Time, within time.Duration) (time.Time, bool) {
	eval := cron.NewEvaluator()
	for window := min(time.Second, within); ; window = min(window*2, within) {
		tick, err := eval.Next(s.Cron, s.Timezone, at.Add(-window-time.Millisecond))
		if err != nil {
			return time.Time{}, false
		}
		if !tick.After(at) {
			for {
				next, err := eval.Next(s.Cron, s.Timezone, tick)
				if err != nil || next.After(at) {
					return tick, true
				}
				tick = next
			}
		}
		if window == within {
			return time.Time{}, false
		}
	}
}
