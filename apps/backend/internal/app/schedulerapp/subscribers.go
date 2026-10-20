package schedulerapp

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/runwisp/station-backend/internal/core"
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
		if err := wake.Bump(ctx, orgID, clock.Now().UnixMilli()); err != nil {
			logger.Warn("wake event: bump", "orgId", orgID, "err", err)
		}
		if nudge != nil {
			nudge()
		}
	}

	inventories := &orgSlots{max: maxOrgInventories}
	if err := bus.Subscribe(ctx, msg.TopicFilterEventsRunner, "scheduler", func(m core.InboundMessage) {
		switch {
		case strings.HasSuffix(m.Topic, ".connected"):
			var ev msg.RunnerConnectedEvent
			if err := wire.Decode(m.Data, &ev); err != nil {
				logger.Warn("wake event: bad runner.connected", "err", err)
				return
			}
			handleRunnerConnected(ctx, repos, reg, rn, disconnectGrace, clock, logger, ev)
			bump(ev.OrgID)
		case strings.HasSuffix(m.Topic, ".disconnected"):
			var ev msg.RunnerDisconnectedEvent
			if err := wire.Decode(m.Data, &ev); err != nil {
				logger.Warn("wake event: bad runner.disconnected", "err", err)
				return
			}
			// Reconcile off the subscription goroutine: the grace wait must not
			// stall other wake events.
			go func() {
				if reconcileDisconnect(ctx, repos, reg, term, disconnectGrace, rn, clock, logger, ev) {
					bump(ev.OrgID)
				}
			}()
		case strings.HasSuffix(m.Topic, ".inventory"):
			var ev msg.RunnerInventoryEvent
			if err := wire.Decode(m.Data, &ev); err != nil {
				logger.Warn("wake event: bad runner.inventory", "err", err)
				return
			}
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
		}
	}); err != nil {
		return fmt.Errorf("subscribe runner events: %w", err)
	}

	if err := bus.Subscribe(ctx, msg.TopicFilterEventsSchedule, "scheduler", func(m core.InboundMessage) {
		var ev msg.ScheduleEvent
		if err := wire.Decode(m.Data, &ev); err != nil {
			logger.Warn("wake event: bad schedule event", "err", err)
			return
		}
		bump(ev.OrgID)
	}); err != nil {
		return fmt.Errorf("subscribe schedule events: %w", err)
	}
	return nil
}

// subscribeReports drains the queued terminal-report copy on
// cmd.execution.report.> (the Hub's dual-publish twin of the best-effort
// events.execution.*.update) with one consumer. Each message reuses
// statewriter's idempotent terminal apply, so consuming both the best-effort
// event and this copy converges.
func subscribeReports(ctx context.Context, consumers core.QueueConsumerFactory, sw *statewriter.Writer, publisher core.EventPublisher, logger *slog.Logger) error {
	const maxDeliver = 5
	consumer, err := consumers.NewQueueConsumer(ctx, core.QueueConsumerConfig{
		Consumer:    msg.ConsumerSchedulerReport,
		FilterTopic: msg.TopicFilterCmdExecutionReport,
		Batch:       8,
		MaxDeliver:  maxDeliver,
		AckWait:     30 * time.Second,
	})
	if err != nil {
		return fmt.Errorf("create report consumer: %w", err)
	}
	go func() {
		if err := consumer.Run(ctx, func(c context.Context, m core.InboundMessage) error {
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
		}); err != nil && !errors.Is(err, context.Canceled) {
			logger.Error("report consumer exited", "err", err)
		}
	}()
	return nil
}

// reportDone tells Hub a daemon's queued report is done with, so it can ack
// the daemon's update (or, failed, make the daemon resend it). Reports from
// other producers carry no connection and announce nothing.
func reportDone(ctx context.Context, publisher core.EventPublisher, data []byte, failed bool, logger *slog.Logger) {
	var ev msg.ExecutionUpdateEvent
	if wire.Decode(data, &ev) != nil || ev.ConnectionID == "" || ev.Seq <= 0 {
		return
	}
	done := msg.ExecutionReportDone{OrgID: ev.OrgID, ConnectionID: ev.ConnectionID, Seq: ev.Seq, Failed: failed}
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
		consumer, err := consumers.NewQueueConsumer(ctx, core.QueueConsumerConfig{
			Consumer:    msg.ConsumerNotifyDelivery,
			FilterTopic: msg.TopicNotificationRaisedAll,
			// One at a time: a claimed batch would wait out a slow channel
			// in front of it.
			Batch: 1,
			// Shared with the consumer's final-attempt delivery-failure surface; both
			// must agree, so both read notifydelivery.MaxDeliver.
			MaxDeliver: notifydelivery.MaxDeliver,
			AckWait:    30 * time.Second,
		})
		if err != nil {
			return fmt.Errorf("create notify consumer: %w", err)
		}
		go func() {
			if err := consumer.Run(ctx, nc.Handle); err != nil && !errors.Is(err, context.Canceled) {
				logger.Error("notify consumer exited", "err", err)
			}
		}()
	}
	return nil
}
