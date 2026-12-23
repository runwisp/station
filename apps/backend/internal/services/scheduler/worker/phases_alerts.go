package worker

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/services/scheduler/notifydelivery"
)

// raiseDueAlerts raises run.late for the runs that haven't started
// LateStartAfter after they were due, and run.long_running for those still
// going past their task's warnAfter. Claiming a run disarms it, so it alerts
// once per deadline; the deadlines are wake candidates (nextWake). How a burst
// folds, and which alerts would only repeat another one, is the consumer's
// part (notifydelivery).
func (w *Worker) raiseDueAlerts(ctx context.Context, orgID string, bundle OrgRepos, now time.Time) error {
	due, err := bundle.Executions.ClaimDueAlerts(ctx, now, MaxExpiredPerCycle)
	if err != nil {
		return fmt.Errorf("claim due alerts: %w", err)
	}
	if len(due) == 0 {
		return nil
	}
	tasks := map[string]domain.Task{}
	var alerts []msg.NotificationRaisedEvent
	late := map[[2]string]int{} // late runs by runner and reason
	for _, exec := range due {
		task, ok := tasks[exec.TaskID]
		if !ok {
			// Claimed already, so a failed read must not drop the alert: it
			// goes out without the task's name.
			if task, err = bundle.Tasks.GetTaskByID(ctx, exec.TaskID); err != nil {
				if errors.Is(err, core.ErrNotFound) {
					continue // deleted, its runs with it
				}
				w.logger.Warn("worker: alert task fetch", "executionId", exec.ID, "err", err)
				task = domain.Task{ID: exec.TaskID, Enabled: true}
			}
			tasks[exec.TaskID] = task
		}
		ev := msg.NotificationRaisedEvent{
			OrgID: orgID, TaskID: exec.TaskID, TaskName: task.Name,
			ExecutionID: exec.ID, RunnerID: exec.RunnerID, OccurredAt: now.UnixMilli(),
		}
		switch {
		case exec.Status == domain.ExecutionStatusRunning:
			ev.Kind = string(domain.KindRunLongRunning)
			ev.Detail = "The run is still going."
			if exec.StartedAt != nil {
				ev.Detail = "The run is still going after " + shortDuration(now.Sub(*exec.StartedAt)) + "."
			}
		case !task.MayStart(exec):
			continue // its next dispatch attempt ends it as skipped
		default:
			ev.Kind = string(domain.KindRunLate)
			switch {
			case !w.dispatcher.Online(orgID, exec.RunnerID):
				ev.EndReason = notifydelivery.LateRunnerOffline
			case exec.Status == domain.ExecutionStatusPending:
				ev.EndReason = notifydelivery.LateQueued
			default:
				ev.EndReason = notifydelivery.LateSentToRunner
			}
			late[[2]string{exec.RunnerID, ev.EndReason}]++
		}
		alerts = append(alerts, ev)
	}
	for _, ev := range alerts {
		if ev.Kind == string(domain.KindRunLate) {
			subject := "It was"
			if n := late[[2]string{ev.RunnerID, ev.EndReason}]; n > 1 {
				subject = fmt.Sprintf("%d runs on this runner were", n)
			}
			ev.Detail = fmt.Sprintf("%s due more than %s ago. %s", subject, shortDuration(domain.LateStartAfter), lateWhy[ev.EndReason])
		}
		w.terminalizer.Raise(context.WithoutCancel(ctx), ev)
	}
	return nil
}

// lateWhy ends a late alert's text with what holds the run up.
var lateWhy = map[string]string{
	notifydelivery.LateRunnerOffline: "The runner is offline.",
	notifydelivery.LateQueued:        "Waiting behind other runs.",
	notifydelivery.LateSentToRunner:  "Sent to the runner, which hasn't reported a start.",
}

// shortDuration is d as "1h30m", "45m" or "30s": whole minutes from one minute
// on, without the zero units time.Duration prints.
func shortDuration(d time.Duration) string {
	if d < time.Minute {
		return d.Round(time.Second).String()
	}
	s := strings.TrimSuffix(d.Truncate(time.Minute).String(), "0s")
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}
