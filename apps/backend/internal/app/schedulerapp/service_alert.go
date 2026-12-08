package schedulerapp

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/wire"
	"github.com/runwisp/station-backend/internal/services/scheduler/statewriter"
	"github.com/runwisp/station-backend/internal/services/scheduler/worker"
)

// subscribeServiceAlerts turns Hub's service-entered-fatal/degraded (and
// running-again) events into service.fatal / service.degraded /
// service.recovered notifications. Subscribed in the "scheduler" group, so each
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
// notification. A service the task table doesn't have (yet) is named by what
// its daemon calls it.
func raiseServiceAlert(ctx context.Context, repos worker.RepoFactory, raise func(context.Context, msg.NotificationRaisedEvent), logger *slog.Logger, ev msg.ServiceAlertEvent) {
	if ev.OrgID == "" || !ev.Service.Valid() {
		return
	}
	name, taskID := cmp.Or(ev.Service.TaskName, ev.Service.TaskID), ""
	bundle, closeFn, err := repos.Open(ctx, ev.OrgID)
	if err != nil {
		// Still alert, just with the daemon's name for it.
		logger.Warn("service alert: open org db", "orgId", ev.OrgID, "err", err)
	} else {
		defer closeFn()
		// A daemon only reports its own services, so it can't name (and alert
		// as) another runner's task.
		task, terr := statewriter.ServiceTask(ctx, ev.RunnerID, ev.Service, bundle.Tasks.GetTaskByID, bundle.Tasks.GetTaskByRunnerName)
		switch {
		case terr == nil:
			name, taskID = task.Name, task.ID
		case !errors.Is(terr, core.ErrNotFound):
			logger.Warn("service alert: task lookup", "orgId", ev.OrgID, "service", ev.Service, "err", terr)
		}
	}
	kind := domain.KindServiceFatal
	// The title already names the service, runner and state; say only what it means.
	detail := "The runner gave up restarting it."
	switch domain.ServiceState(ev.State) {
	case domain.ServiceStateDegraded:
		kind = domain.KindServiceDegraded
		detail = "Not every instance is running."
	case domain.ServiceStateRunning:
		kind, detail = domain.KindServiceRecovered, ""
	}
	// Exit code 0 is an instance that ended cleanly (or a starting one that
	// hasn't run yet): it says nothing about what is wrong.
	switch {
	case ev.LastSignal != "":
		detail += fmt.Sprintf(" Last killed by %s.", ev.LastSignal)
	case ev.LastExitCode != nil && *ev.LastExitCode != 0:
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
