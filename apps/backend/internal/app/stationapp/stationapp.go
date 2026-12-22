// Package stationapp runs the whole station: the hub, scheduler and api modules
// against one shared set of providers, behind one public listener (dashboard,
// REST, SSE, daemon WS, blob store) and one ops listener (/healthz, /readyz,
// /metrics). The host opens the providers; Run wires and serves them.
package stationapp

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/runwisp/station-backend/internal/app/apiapp"
	"github.com/runwisp/station-backend/internal/app/appstate"
	"github.com/runwisp/station-backend/internal/app/hubapp"
	"github.com/runwisp/station-backend/internal/app/schedulerapp"
	"github.com/runwisp/station-backend/internal/core"
	platformrepo "github.com/runwisp/station-backend/internal/db/platform/repo"
	"github.com/runwisp/station-backend/internal/platform/buildinfo"
	"github.com/runwisp/station-backend/internal/platform/config"
	"github.com/runwisp/station-backend/internal/platform/dashurl"
	"github.com/runwisp/station-backend/internal/platform/httpx"
	applog "github.com/runwisp/station-backend/internal/platform/log"
	"github.com/runwisp/station-backend/internal/platform/metrics"
	"github.com/runwisp/station-backend/internal/platform/providers"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/platform/update"
	"github.com/runwisp/station-backend/internal/services/scheduler/licensing"
)

// Providers is the already-opened provider set the modules share. The host
// owns their lifecycle and closes them after Run returns.
type Providers struct {
	Metrics     *metrics.Registry
	MQ          *providers.Messaging
	Storage     *providers.Storage
	PlatformDB  *sql.DB
	OrgOpener   core.OrgDBOpener
	Provisioner core.OrgProvisioner

	APIStores       appstate.APIStores
	SchedulerStores appstate.SchedulerStores
	HubStores       appstate.HubStores

	// NoInstanceLease skips the single-instance lease, for a host that already
	// guarantees one scheduler per database by other means.
	NoInstanceLease bool
	// License replaces the built-in license (key, lease and machine meter);
	// nil uses it.
	License core.License
	// LogIndexGate decides per org whether archived logs are indexed and
	// searchable; nil allows every org.
	LogIndexGate core.LogIndexGate
}

// Run serves the station until ctx is done or a module fails. Shutdown: the
// hub starts draining its sockets the moment the run context ends, alongside
// the public listener's shutdown (a draining hub refuses new upgrades itself,
// so no daemon attaches meanwhile). Run waits for the drain, so the bus and
// state, closed by the host after Run returns, are still open for the
// sockets' Unregister writes; then the scheduler is waited out.
func Run(ctx context.Context, logger *slog.Logger, cfg config.Config, p Providers) error {
	logger.Info("station starting",
		"version", buildinfo.Version,
		"addr", cfg.API.HTTP.Addr,
		"opsAddr", cfg.Ops.Addr,
	)
	// Daemons need neither URL: an unset upload base makes the hub complete each
	// upload URL with the origin that daemon dialled. A loopback base set by
	// hand, though, strands every daemon on another host.
	if base := cfg.API.Storage.PublicBase; p.Storage.Handler != nil && config.IsLoopbackURL(base) {
		logger.Warn("RUNWISP_STORAGE_BASE_URL is a loopback address; daemons on other hosts cannot upload log archives (unset it to use the address each daemon connects to)",
			"storageBaseUrl", base)
	}
	// One resolver for both modules, so an origin the api learns from an
	// owner's sign-in reaches the scheduler's notification links too.
	dash := dashurl.New(cfg.API.DashURL, platformrepo.New(p.PlatformDB, p.Metrics), logger)
	if err := dash.Load(ctx); err != nil {
		return fmt.Errorf("dashboard url: %w", err)
	}

	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()

	leaseLost := make(chan error, 1)
	var downtime func(now time.Time) (from, until time.Time)
	if !p.NoInstanceLease {
		lease := newInstanceLease(p.PlatformDB, timex.System(), logger)
		if err := lease.acquire(ctx); err != nil {
			return err
		}
		downtime = lease.downtime
		// Deferred first, so it runs last: after the scheduler and hub have stopped.
		defer lease.release()
		go func() {
			if err := lease.keep(runCtx); err != nil {
				leaseLost <- err
				cancelRun()
			}
		}()
	}

	// The license is read by the api (daemon admission, signup, GET
	// /license); the scheduler samples its meter and renews its lease. A
	// failed load only starts it lenient: no known machines, and not over the
	// limit until the next sample.
	license, meter := p.License, (*licensing.Service)(nil)
	if license == nil {
		meter = licensing.New(licensing.Deps{
			Key:     cfg.Scheduler.LicenseKey,
			Server:  cfg.Scheduler.LicenseServer,
			Version: buildinfo.Version,
			Store:   platformrepo.New(p.PlatformDB, p.Metrics),
			Live:    p.SchedulerStores.Machines,
			Clock:   timex.System(),
			Logger:  logger,
		})
		if err := meter.Load(ctx); err != nil {
			logger.Warn("license meter: load", "err", err)
		}
		license = meter
	}

	// The update check runs in the scheduler, which has the repos its ping
	// counts from; the api shows what it found. Dev builds never check.
	var updates *update.Checker
	if cfg.Scheduler.CheckUpdates && buildinfo.Version != "dev" {
		updates = &update.Checker{Version: buildinfo.Version, Clock: timex.System(), Logger: logger}
	}

	hub, err := hubapp.Start(runCtx, logger, cfg.Hub, hubapp.Infra{
		Metrics:   p.Metrics,
		Stores:    p.HubStores,
		MQ:        p.MQ,
		OrgOpener: p.OrgOpener,
	})
	if err != nil {
		return fmt.Errorf("hub: %w", err)
	}

	// Hijacked daemon sockets are invisible to http.Server.Shutdown, so the
	// drain runs on its own instead of after apiapp.Run: started serially it
	// would wait out the API's whole shutdown first.
	hubDrained := make(chan struct{})
	go func() {
		defer close(hubDrained)
		<-runCtx.Done()
		drainCtx, drainCancel := context.WithTimeout(context.Background(), cfg.Hub.HTTP.ShutdownGrace)
		defer drainCancel()
		hub.Shutdown(drainCtx)
	}()

	opsSrv, opsErrCh := httpx.StartOpsServer(httpx.OpsServerConfig{
		Addr:         cfg.Ops.Addr,
		ReadTimeout:  cfg.Ops.ReadTimeout,
		Version:      buildinfo.Version,
		Metrics:      p.Metrics.Handler(),
		ReadyTimeout: 2 * time.Second,
		ReadyChecks: map[string]httpx.ReadyCheck{
			"db": p.PlatformDB.PingContext,
		},
	}, logger)
	opsFailed := make(chan error, 1)
	if opsErrCh != nil {
		go func() {
			if err := <-opsErrCh; err != nil {
				opsFailed <- fmt.Errorf("ops listener: %w", err)
				cancelRun()
			}
		}()
	}

	// A scheduler that dies takes the station down with it, rather than leaving
	// a station that accepts runs nothing will dispatch.
	schedDone := make(chan error, 1)
	go func() {
		err := schedulerapp.Run(runCtx, logger, cfg.Scheduler, schedulerapp.Infra{
			Metrics:    p.Metrics,
			Stores:     p.SchedulerStores,
			MQ:         p.MQ,
			Storage:    p.Storage,
			PlatformDB: p.PlatformDB,
			OrgOpener:  p.OrgOpener,
			DashURL:    dash,
			License:    license,
			Meter:      meter,
			LogIndex:   p.LogIndexGate,
			Updates:    updates,
			Downtime:   downtime,
		})
		cancelRun()
		schedDone <- err
	}()

	applog.PrintListening(cfg.Log.Format, httpx.DisplayURL(cfg.API.HTTP.Addr))
	// Set here rather than at load so a host's override of the scheduler
	// setting reaches the dashboard too, and a dev build, which never checks,
	// doesn't claim to.
	cfg.API.CheckUpdates = updates != nil
	cfg.API.RetentionRuns = cfg.Scheduler.RetentionRuns
	apiErr := apiapp.Run(runCtx, logger, cfg.API, apiapp.Infra{
		Metrics:     p.Metrics,
		Stores:      p.APIStores,
		MQ:          p.MQ,
		Storage:     p.Storage,
		PlatformDB:  p.PlatformDB,
		OrgOpener:   p.OrgOpener,
		Provisioner: p.Provisioner,
		DashURL:     dash,
		License:     license,
		LogIndex:    p.LogIndexGate,
		Updates:     updates,
		HubWS:       hub.Handler,
		HubWSPath:   hubapp.WSPath,
	})
	cancelRun()

	<-hubDrained
	err = errors.Join(apiErr, <-schedDone)
	if opsSrv != nil {
		opsCtx, opsCancel := context.WithTimeout(context.Background(), cfg.Ops.ShutdownGrace)
		defer opsCancel()
		_ = opsSrv.Shutdown(opsCtx)
	}
	select {
	case opsErr := <-opsFailed:
		err = errors.Join(err, opsErr)
	default:
	}
	select {
	case leaseErr := <-leaseLost:
		err = errors.Join(err, leaseErr)
	default:
	}
	if err == nil {
		logger.Info("station stopped")
	}
	return err
}
