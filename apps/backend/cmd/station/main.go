// Command station runs RunWisp Station: the api, scheduler and hub modules in
// one process against one shared set of providers: in-memory state
// (appstate.State), an in-process event bus, Postgres (RUNWISP_DATABASE_URL),
// and a filesystem blob store for log archives. Schemas migrate on boot, so a fresh install self-initializes.
//
// The modules MUST consume the same provider instances: the in-memory state
// and the event bus live in process memory. In particular the connection
// registry is one shared instance (hub writes it; api and scheduler read it).
//
// Listeners: RUNWISP_HTTP_ADDR (:8787) serves everything public: dashboard,
// REST, SSE, log-archive storage and the daemon WS, so a daemon points at the
// same URL as the browser. RUNWISP_METRICS_ADDR (127.0.0.1:9787) serves
// /healthz, /readyz and /metrics, loopback-only by default.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	orgrepo "github.com/runwisp/station-backend/internal/db/org/repo"

	// Bundled zone database: invite emails print expiry in the inviter's zone,
	// and the host (or a scratch image) may ship no zoneinfo.
	_ "time/tzdata"

	"github.com/runwisp/station-backend/internal/app/appstate"
	"github.com/runwisp/station-backend/internal/app/stationapp"
	"github.com/runwisp/station-backend/internal/platform/config"
	applog "github.com/runwisp/station-backend/internal/platform/log"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/metrics"
	"github.com/runwisp/station-backend/internal/platform/providers"
)

func main() {
	if len(os.Args) > 1 {
		os.Exit(command(os.Args[1:], os.Stdout, os.Stderr))
	}

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	logger := applog.New(cfg.Log)
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, logger, cfg); err != nil {
		logger.Error("station exited with error", "err", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, logger *slog.Logger, cfg config.Config) error {
	mx := metrics.New(metrics.ServiceStation)

	mq, err := providers.OpenMessaging(logger)
	if err != nil {
		return fmt.Errorf("messaging: %w", err)
	}
	defer mq.Close()

	// Its HTTP handler is mounted on the public listener, which the public base
	// URL must point at.
	storage, err := providers.OpenStorage(cfg.API.Storage, cfg.API.Auth.SecretKey)
	if err != nil {
		return fmt.Errorf("storage: %w", err)
	}
	defer storage.Close()

	dbCtx, cancelDB := context.WithTimeout(ctx, dbStartTimeout)
	db, err := providers.OpenDatabase(dbCtx, cfg.API.Database, logger)
	cancelDB()
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	// Runs once stationapp.Run has returned, so the pools close only after
	// every module has drained.
	defer func() {
		if err := db.Close(); err != nil {
			logger.Warn("close database", "err", err)
		}
	}()
	platformDB, orgOpener, provisioner := db.Platform, db.Opener, db.Provisioner

	// One shared in-memory state bundle. The registry's audit/event surfaces
	// come from Hub's wiring, the registry's only writer.
	state := appstate.NewState(appstate.StateDeps{
		PlatformDB:    platformDB,
		Publisher:     mq.Publisher,
		Repo:          orgrepo.NewFor[memstate.AuditRepo](orgOpener, mx),
		ConnectionTTL: cfg.Hub.Hub.RegistryTTL(),
		Logger:        logger,
	})

	return stationapp.Run(ctx, logger, cfg, stationapp.Providers{
		Metrics:         mx,
		MQ:              mq,
		Storage:         storage,
		PlatformDB:      platformDB,
		OrgOpener:       orgOpener,
		Provisioner:     provisioner,
		APIStores:       appstate.NewAPIStores(state),
		SchedulerStores: appstate.NewSchedulerStores(state),
		HubStores:       appstate.NewHubStores(state),
	})
}

// dbStartTimeout bounds connecting to the database and migrating it.
const dbStartTimeout = 2 * time.Minute
