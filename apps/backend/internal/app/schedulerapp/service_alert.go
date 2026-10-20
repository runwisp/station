package schedulerapp

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/wire"
	"github.com/runwisp/station-backend/internal/services/scheduler/worker"
)

// subscribeServiceAlerts turns Hub's service-entered-fatal/degraded events into
// service.fatal / service.degraded notifications. Subscribed in the "scheduler" group, so each
// event is handled once; stateless (the transition detection already happened
// in Hub).
func subscribeServiceAlerts(ctx context.Context, bus core.Subscriber, repos worker.RepoFactory, raise func(context.Context, msg.NotificationRaisedEvent), logger *slog.Logger) error {
	if err := bus.Subscribe(ctx, msg.TopicServiceAlertAll, "scheduler", func(m core.InboundMessage) {
		var ev msg.ServiceAlertEvent
		if err := wire.Decode(m.Data, &ev); err != nil {
			logger.Warn("service alert: bad event", "err", err)
			return
		}
		raiseServiceAlert(ctx, repos, raise, logger, ev)
	}); err != nil {
		return fmt.Errorf("subscribe service alerts: %w", err)
	}
	return nil
}

// raiseServiceAlert resolves the service's display name and raises the
// notification. ev.TaskID is the service registry key: a task ULID for a
// station-declared service, or the bare name of a TOML-synced one, looked up
// on the alert's runner. A miss in the task table falls back to the key itself
// as the name.
func raiseServiceAlert(ctx context.Context, repos worker.RepoFactory, raise func(context.Context, msg.NotificationRaisedEvent), logger *slog.Logger, ev msg.ServiceAlertEvent) {
	if ev.OrgID == "" || ev.TaskID == "" {
		return
	}
	name, taskID := ev.TaskID, ""
	bundle, closeFn, err := repos.Open(ctx, ev.OrgID)
	if err != nil {
		// Still alert, just with the raw key as the name.
		logger.Warn("service alert: open org db", "orgId", ev.OrgID, "err", err)
	} else {
		defer closeFn()
		task, terr := bundle.Tasks.GetTaskByID(ctx, ev.TaskID)
		if terr == nil && task.RunnerID != ev.RunnerID {
			// Another runner's task: a daemon only reports its own services,
			// so it can't name (and alert as) a task it doesn't run.
			terr = core.ErrNotFound
		}
		if errors.Is(terr, core.ErrNotFound) {
			// A TOML-synced service is keyed by its bare name, unique per runner.
			task, terr = bundle.Tasks.GetTaskByRunnerName(ctx, ev.RunnerID, ev.TaskID)
		}
		switch {
		case terr == nil:
			name, taskID = task.Name, task.ID
		case !errors.Is(terr, core.ErrNotFound):
			logger.Warn("service alert: task lookup", "orgId", ev.OrgID, "taskId", ev.TaskID, "err", terr)
		}
	}
	kind := domain.KindServiceFatal
	// The title already names the service, runner and state; say only what it means.
	detail := "The runner gave up restarting it."
	if ev.State == string(domain.ServiceStateDegraded) {
		kind = domain.KindServiceDegraded
		detail = "Not every instance is running."
	}
	// Exit code 0 is an instance that ended cleanly (or a starting one that
	// hasn't run yet): it says nothing about what is wrong.
	if ev.LastExitCode != nil && *ev.LastExitCode != 0 {
		detail += fmt.Sprintf(" Last exit code: %d.", *ev.LastExitCode)
	}
	raise(ctx, msg.NotificationRaisedEvent{
		OrgID:      ev.OrgID,
		TaskID:     taskID,
		TaskName:   name,
		RunnerID:   ev.RunnerID,
		Kind:       string(kind),
		Detail:     detail,
		OccurredAt: ev.At,
	})
}
