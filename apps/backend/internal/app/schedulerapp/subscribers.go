package schedulerapp

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/platform/wire"
	"github.com/runwisp/station-backend/internal/services/scheduler/notifydelivery"
	"github.com/runwisp/station-backend/internal/services/scheduler/orgrepos"
	"github.com/runwisp/station-backend/internal/services/scheduler/statewriter"
	"github.com/runwisp/station-backend/internal/services/scheduler/terminalize"
)

// subscribeWakeEvents bumps the org's wake on schedule changes + runner
// connect events, and reconciles in-flight executions on runner disconnects.
// Each subscribes in the "scheduler" group, so an event is handled once.
// nudge (nil-safe) interrupts the worker's idle sleep so the bumped org is
// claimed immediately instead of on the next sleepIdle poll.
func subscribeWakeEvents(ctx context.Context, bus core.Subscriber, repos *orgrepos.Factory, wake *memstate.WakeIndex, term *terminalize.Terminalizer, reg *memstate.ConnectionRegistry, disconnectGrace time.Duration, rn *runnerNotifier, nudge func(), clock timex.Clock, logger *slog.Logger) error {
	bump := func(orgID string) {
		if orgID == "" {
			return
		}
		wake.Bump(orgID, clock.Now().UnixMilli())
		if nudge != nil {
			nudge()
		}
	}

	inventories := &orgSlots{max: maxOrgInventories}
	connected := wire.Handler(logger, "wake event: bad runner.connected", func(ev msg.RunnerConnectedEvent) {
		handleRunnerConnected(ctx, repos, reg, rn, disconnectGrace, clock, logger, ev)
		bump(ev.OrgID)
	})
	disconnected := wire.Handler(logger, "wake event: bad runner.disconnected", func(ev msg.RunnerDisconnectedEvent) {
		// Reconcile off the subscription goroutine: the grace wait must not
		// stall other wake events.
		go func() {
			if reconcileDisconnect(ctx, repos, reg, term, disconnectGrace, rn, clock, logger, ev) {
				bump(ev.OrgID)
			}
		}()
	})
	inventory := wire.Handler(logger, "wake event: bad runner.inventory", func(ev msg.RunnerInventoryEvent) {
		if !inventories.take(ev.OrgID) {
			logger.Warn("inventory: too many in flight for the org, skipped", "orgId", ev.OrgID, "connId", ev.ConnectionID)
			return
		}
		go func() {
			defer inventories.give(ev.OrgID)
			if handleRunnerInventory(ctx, repos, reg, term, clock, logger, ev) {
				bump(ev.OrgID)
			}
		}()
	})
	if err := bus.Subscribe(ctx, msg.TopicFilterEventsRunner, "scheduler", func(m core.InboundMessage) {
		switch {
		case strings.HasSuffix(m.Topic, ".connected"):
			connected(m)
		case strings.HasSuffix(m.Topic, ".disconnected"):
			disconnected(m)
		case strings.HasSuffix(m.Topic, ".inventory"):
			inventory(m)
		}
	}); err != nil {
		return fmt.Errorf("subscribe runner events: %w", err)
	}

	if err := bus.Subscribe(ctx, msg.TopicFilterEventsSchedule, "scheduler", wire.Handler(logger, "wake event: bad schedule event", func(ev msg.ScheduleEvent) {
		bump(ev.OrgID)
	})); err != nil {
		return fmt.Errorf("subscribe schedule events: %w", err)
	}
	return nil
}

// consume runs handler on the queue consumer cfg describes, until ctx ends.
func consume(ctx context.Context, consumers core.QueueConsumerFactory, name string, cfg core.QueueConsumerConfig, logger *slog.Logger, handler func(context.Context, core.InboundMessage) error) error {
	consumer, err := consumers.NewQueueConsumer(ctx, cfg)
	if err != nil {
		return fmt.Errorf("create %s consumer: %w", name, err)
	}
	go func() {
		if err := consumer.Run(ctx, handler); err != nil && !errors.Is(err, context.Canceled) {
			logger.Error(name+" consumer exited", "err", err)
		}
	}()
	return nil
}

// subscribeReports drains the queued terminal-report copy on
// cmd.execution.report.> (the Hub's dual-publish twin of the best-effort
// events.execution.*.update) with one consumer. Each message reuses
// statewriter's idempotent terminal apply, so consuming both the best-effort
// event and this copy converges.
func subscribeReports(ctx context.Context, consumers core.QueueConsumerFactory, sw *statewriter.Writer, publisher core.EventPublisher, logger *slog.Logger) error {
	const maxDeliver = 5
	return consume(ctx, consumers, "report", core.QueueConsumerConfig{
		Consumer:    msg.ConsumerSchedulerReport,
		FilterTopic: msg.TopicFilterCmdExecutionReport,
		Batch:       8,
		MaxDeliver:  maxDeliver,
		AckWait:     30 * time.Second,
	}, logger, func(c context.Context, m core.InboundMessage) error {
		// A report that panics on its last delivery is dropped by the
		// queue: announce it failed first, or Hub waits on it for good
		// and the connection's acks stall. The bus logs the panic.
		defer func() {
			if r := recover(); r != nil {
				if m.NumDelivered >= maxDeliver {
					reportDone(c, publisher, m.Data, true, logger)
				}
				panic(r)
			}
		}()
		err := sw.HandleReport(c, m.Data)
		if err == nil || m.NumDelivered >= maxDeliver {
			reportDone(c, publisher, m.Data, err != nil, logger)
		}
		return err
	})
}

// minUsageRun is how long a failed run has to take for its CPU and memory history
// to be worth fetching when it finishes: a shorter one has two buckets at most.
// Any other run's is only fetched when somebody opens it.
const minUsageRun = 5 * time.Second

// reportDone tells Hub a daemon's queued report is done with, so it can ack
// the daemon's update (or, failed, make the daemon resend it). Reports from
// other producers carry no connection and announce nothing. The API fetches a
// failed run's CPU and memory history on it.
func reportDone(ctx context.Context, publisher core.EventPublisher, data []byte, failed bool, logger *slog.Logger) {
	var ev msg.ExecutionUpdateEvent
	if wire.Decode(data, &ev) != nil || ev.ConnectionID == "" || ev.Seq <= 0 {
		return
	}
	done := msg.ExecutionReportDone{OrgID: ev.OrgID, ConnectionID: ev.ConnectionID, Seq: ev.Seq, Failed: failed}
	if !failed && ev.Status != string(domain.ExecutionStatusOK) && ev.PeakMemoryBytes != nil && ev.StartedAt != nil && ev.FinishedAt != nil &&
		ev.FinishedAt.Sub(*ev.StartedAt) >= minUsageRun {
		done.RunnerID, done.ExecutionID = ev.RunnerID, ev.ExecutionID
	}
	if err := publisher.Publish(ctx, msg.TopicExecutionReportDone, done); err != nil {
		logger.Warn("report done: publish", "connId", ev.ConnectionID, "seq", ev.Seq, "err", err)
	}
}

// notifyWorkers is how many notifications are delivered at once. The queue
// leases one per org at a time, so an org whose channels time out holds one
// worker while the others serve every other org.
const notifyWorkers = 8

// subscribeNotifications drains the notification queue
// (events.notification.*.raised) with the notify-delivery consumer. A
// handler error Naks → the queue redelivers with backoff; the consumer dedups
// already-served sinks so a redelivery only re-attempts what failed.
func subscribeNotifications(ctx context.Context, consumers core.QueueConsumerFactory, nc *notifydelivery.Consumer, logger *slog.Logger) error {
	for range notifyWorkers {
		if err := consume(ctx, consumers, "notify", core.QueueConsumerConfig{
			Consumer:    msg.ConsumerNotifyDelivery,
			FilterTopic: msg.TopicNotificationRaisedAll,
			// One at a time: a claimed batch would wait out a slow channel
			// in front of it.
			Batch: 1,
			// Shared with the consumer's final-attempt delivery-failure surface; both
			// must agree, so both read notifydelivery.MaxDeliver.
			MaxDeliver: notifydelivery.MaxDeliver,
			AckWait:    30 * time.Second,
		}, logger, nc.Handle); err != nil {
			return err
		}
	}
	return nil
}
