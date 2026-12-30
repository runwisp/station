// Package schedulerapp is the scheduler module's composition root: it wires
// the worker, statewriter, dispatch path, queue consumers, and the wake seeder
// against already-opened provider ports, then runs until ctx is done.
package schedulerapp

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"time"

	orgrepo "github.com/runwisp/station-backend/internal/db/org/repo"

	"github.com/runwisp/station-backend/internal/app/appstate"
	"github.com/runwisp/station-backend/internal/core"
	platformrepo "github.com/runwisp/station-backend/internal/db/platform/repo"
	"github.com/runwisp/station-backend/internal/logindex/bloomshard"
	"github.com/runwisp/station-backend/internal/logobject"
	"github.com/runwisp/station-backend/internal/platform/config"
	"github.com/runwisp/station-backend/internal/platform/cron"
	"github.com/runwisp/station-backend/internal/platform/dashurl"
	"github.com/runwisp/station-backend/internal/platform/metrics"
	"github.com/runwisp/station-backend/internal/platform/notifyx"
	"github.com/runwisp/station-backend/internal/platform/providers"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/platform/update"
	"github.com/runwisp/station-backend/internal/services/scheduler/dispatch"
	"github.com/runwisp/station-backend/internal/services/scheduler/licensing"
	"github.com/runwisp/station-backend/internal/services/scheduler/logindexer"
	"github.com/runwisp/station-backend/internal/services/scheduler/notifydelivery"
	"github.com/runwisp/station-backend/internal/services/scheduler/orgpurge"
	"github.com/runwisp/station-backend/internal/services/scheduler/orgrepos"
	"github.com/runwisp/station-backend/internal/services/scheduler/rebuild"
	"github.com/runwisp/station-backend/internal/services/scheduler/retention"
	"github.com/runwisp/station-backend/internal/services/scheduler/statewriter"
	"github.com/runwisp/station-backend/internal/services/scheduler/terminalize"
	"github.com/runwisp/station-backend/internal/services/scheduler/worker"
)

// Infra is the set of already-opened provider ports Scheduler consumes. The
// host owns their lifecycle and closes them.
type Infra struct {
	Metrics    *metrics.Registry
	Stores     appstate.SchedulerStores
	MQ         *providers.Messaging
	Storage    *providers.Storage
	PlatformDB *sql.DB
	OrgOpener  core.OrgDBOpener
	// DashURL is the dashboard origin for links in notifications.
	DashURL *dashurl.URL
	// License reports the machine count to the update check.
	License core.License
	// Updates is the update check, run here with the scheduler's repos; nil
	// while it's off.
	Updates *update.Checker
	// Meter is the built-in license, sampled and renewed here; nil when the
	// host provides its own License.
	Meter *licensing.Service
	// LogIndex decides which orgs' archived logs are indexed; nil allows
	// every org.
	LogIndex core.LogIndexGate
	// Downtime is the last time the station was down, up to now; zero times
	// when it wasn't. A check-in due then isn't missed. Nil: never down.
	Downtime func(now time.Time) (from, until time.Time)
}

// Run assembles Scheduler against in and serves until ctx is done.
func Run(ctx context.Context, logger *slog.Logger, cfg config.SchedulerConfig, in Infra) error {
	mx := in.Metrics

	clock := timex.System()
	publisher := in.MQ.Publisher
	// Queue publisher: the notification-raised event targets the notification
	// queue and dispatch/stop target the dispatch queue, all held until a consumer
	// acks them, so a momentarily-busy consumer does not drop the message (a
	// best-effort publish would). Everything else stays on `publisher`.
	queuePublisher := in.MQ.QueuePublisher

	platformRepo := platformrepo.New(in.PlatformDB, mx)

	wake := in.Stores.Wake
	conc := in.Stores.Concurrency

	term := terminalize.New(terminalize.Deps{
		Concurrency: conc,
		Publisher:   publisher,
		Notifier:    queuePublisher,
		Stops:       queuePublisher,
		Clock:       clock,
		Logger:      logger,
		Metrics:     mx,
	})

	// Every capped insert (cron fire, manual enqueue, trigger chain) raises
	// run.queue_full through the org repo bundle's retention inserter.
	registry := in.Stores.Registry
	started := clock.Now()
	startupGrace := started.Add(cfg.DisconnectGrace)
	queueFull := &retention.QueueFullAlert{Raise: term.Raise, Flags: in.Stores.NotifyDedup}
	repoFactory := orgrepos.New(orgrepos.Deps{
		Opener:        in.OrgOpener,
		Clock:         clock,
		Logger:        logger,
		Metrics:       mx,
		RetentionRuns: cfg.RetentionRuns,
		QueueFull:     queueFull,
		// Right after a start the daemons are still reconnecting: until their
		// grace is over they count as online, or runs due by then would find a
		// "full" queue.
		Online: func(orgID, runnerID string) bool {
			return len(registry.ListForOrg(orgID, runnerID)) > 0 || clock.Now().Before(startupGrace)
		},
	})

	secrets, err := config.SecretsBox(cfg.AuthSecretKey)
	if err != nil {
		return fmt.Errorf("secrets box: %w", err)
	}
	disp := dispatch.New(dispatch.Deps{
		Secrets:           secrets,
		Concurrency:       conc,
		Publisher:         publisher,
		DispatchPublisher: queueDispatchPublisher{pub: queuePublisher},
		LogUploads:        in.Storage.Store != nil,
		DefaultLogStorage: cfg.LogStorage.Default,
		Terminalizer:      term,
		Clock:             clock,
		Logger:            logger,
		Registry:          registry,
	})

	rn := &runnerNotifier{
		raise: term.Raise,
		flags: in.Stores.NotifyDedup,
	}
	unseen := &unseenConnections{
		repos: repoFactory, reg: registry, term: term, rn: rn,
		grace: cfg.DisconnectGrace, clock: clock, log: logger, started: started,
	}
	purger := orgpurge.New(orgpurge.Deps{
		Platform:  platformRepo,
		Repos:     orgrepo.NewFor[orgpurge.OrgRepo](in.OrgOpener, mx),
		Blobs:     in.Storage.Deleter,
		Wake:      wake,
		Publisher: publisher,
		Clock:     clock,
		Logger:    logger,
	})
	archives := logobject.Archives{Deleter: in.Storage.Deleter, Lister: in.Storage.Store, Logger: logger}
	// The index over stored archives: a sketch built as each archive lands
	// (statewriter), kept in step with purges (worker). Without storage no
	// archive lands, so it never touches the store.
	indexer := logindexer.New(logindexer.Deps{
		Repos: orgrepo.NewFor[logindexer.Repo](in.OrgOpener, mx),
		Store: struct {
			providers.LogStore
			providers.Deleter
		}{in.Storage.Store, in.Storage.Deleter},
		Index:  &bloomshard.Index{},
		Gate:   in.LogIndex,
		Orgs:   platformRepo,
		Clock:  clock,
		Logger: logger,
	})
	go indexer.Run(ctx)
	if err := indexer.Load(ctx); err != nil {
		logger.Warn("log indexer: re-queue pending runs", "err", err)
	}
	w := worker.New(worker.Deps{
		Archives:               archives,
		Wake:                   wake,
		Concurrency:            conc,
		Publisher:              publisher,
		Repos:                  repoFactory,
		Dispatcher:             disp,
		Terminalizer:           term,
		Cron:                   cron.NewEvaluator(),
		Clock:                  clock,
		Logger:                 logger,
		Metrics:                mx,
		ClaimMax:               cfg.WorkerClaimMax,
		DisconnectGrace:        cfg.DisconnectGrace,
		FirstCycles:            in.Stores.FirstCycles,
		SweepUnseenConnections: unseen.sweep,
		PurgeOrg:               purger.PurgeIfPending,
		LogIndexCheck:          indexer.Check,
		Downtime:               in.Downtime,
	})
	go func() {
		if err := w.Run(ctx); err != nil {
			logger.Error("worker exited", "err", err)
		}
	}()

	sw := statewriter.New(statewriter.Deps{
		Archives:        archives,
		Repos:           repoFactory,
		Concurrency:     conc,
		Wake:            wake,
		Nudge:           w.Nudge,
		Terminalizer:    term,
		Publisher:       publisher,
		OnArchiveLanded: indexer.ArchiveLanded,
		Clock:           clock,
		Logger:          logger,
		Metrics:         mx,
	})
	if err := sw.Subscribe(ctx, in.MQ.Subscriber); err != nil {
		return fmt.Errorf("statewriter subscribe: %w", err)
	}

	// Notification delivery consumer: subscribes to the raised events the
	// statewriter emits above, matches each org's routes, coalesces, and fans
	// out to the configured channels (in-app + outbound).
	notifyBox, err := cfg.Notify.BuildSecretBox(cfg.AuthSecretKey)
	if err != nil {
		return fmt.Errorf("notify secret box: %w", err)
	}
	notifySender := notifyx.NewSender(cfg.Notify.SendmailPath, cfg.Notify.AllowPrivate, cfg.SMTP)
	notifySender.SetMailPolicy(cfg.Notify.MailDomains, platformRepo.IsVerifiedMemberEmail)
	notifyConsumer := notifydelivery.New(notifydelivery.Deps{
		Repos:     orgrepo.NewFor[notifydelivery.Repo](in.OrgOpener, mx),
		Box:       notifyBox,
		Dedup:     in.Stores.NotifyDedup,
		Deliverer: notifySender,
		Publisher: publisher,
		Clock:     clock,
		Logger:    logger,
		DashURL:   in.DashURL,
	})
	if err := subscribeNotifications(ctx, in.MQ.Consumers, notifyConsumer, logger); err != nil {
		return fmt.Errorf("notify delivery subscribe: %w", err)
	}

	if err := subscribeServiceAlerts(ctx, in.MQ.Subscriber, repoFactory, term.Raise, logger); err != nil {
		return fmt.Errorf("service alert subscribe: %w", err)
	}
	if err := newTokenExpiry(term.Raise, clock, logger).subscribe(ctx, in.MQ.Subscriber); err != nil {
		return fmt.Errorf("token expiry subscribe: %w", err)
	}
	if err := subscribeWakeEvents(ctx, in.MQ.Subscriber, repoFactory, wake, term, registry, cfg.DisconnectGrace, rn, w.Nudge, clock, logger); err != nil {
		return fmt.Errorf("wake subscribers: %w", err)
	}

	if err := subscribeOrgDeleted(ctx, in.MQ.Subscriber, purger, w.Nudge, logger); err != nil {
		return fmt.Errorf("org deleted subscribe: %w", err)
	}
	if err := purger.Load(ctx); err != nil {
		return err
	}

	if err := subscribeEnqueue(ctx, in.MQ.Consumers, repoFactory, wake, w.Nudge, clock, logger); err != nil {
		return fmt.Errorf("enqueue subscribe: %w", err)
	}

	if err := subscribeReports(ctx, in.MQ.Consumers, sw, publisher, logger); err != nil {
		return fmt.Errorf("report subscribe: %w", err)
	}

	seeder := &rebuild.Seeder{Orgs: platformRepo, Wake: wake, Clock: clock, Logger: logger}
	go func() {
		if err := seeder.Run(ctx); err != nil {
			logger.Error("wake seeder exited", "err", err)
		}
	}()

	if in.Meter != nil {
		go func() {
			if err := in.Meter.Run(ctx); err != nil {
				logger.Error("license meter exited", "err", err)
			}
		}()
	}

	if in.Updates != nil {
		logger.Info(update.Disclosure)
		src := update.Source{
			Platform: platformRepo,
			Orgs:     repoFactory,
			Machines: func() int { return in.License.Status().Machines },
		}
		go func() {
			if err := in.Updates.Run(ctx, src); err != nil {
				logger.Error("update check exited", "err", err)
			}
		}()
	}

	logger.Info("subscribers ready")
	<-ctx.Done()
	logger.Info("scheduler stopped")
	return nil
}
