// Package appstate is the composition-layer state bundle builder. It assembles the
// per-service sets of internal/core ports a service consumes: sessions,
// idempotency, the runner-auth cache, the HTTP rate limiter, the wake index,
// the concurrency counters, the connection registry, the worker's first-cycle
// memory, and the notify-dedup callbacks. The api/scheduler/hub apps therefore
// receive already-built core.* interfaces and never construct a store
// themselves. This package lives under
// internal/app/** (the unconstrained composition root), which is why it may
// import every impl package at once.
package appstate

import (
	"database/sql"
	"log/slog"
	"time"

	"github.com/runwisp/station-backend/internal/auth/session"
	"github.com/runwisp/station-backend/internal/core"
	platformsqlc "github.com/runwisp/station-backend/internal/db/platform/sqlc"
	"github.com/runwisp/station-backend/internal/platform/memstate"
)

// LiveRegistry is the read-only registry surface the API consumes: the live
// connection lister plus the two heartbeat-snapshot readers, and the live
// machine list. The in-memory ConnectionRegistry satisfies it.
type LiveRegistry interface {
	core.LiveConnectionLister
	core.SystemStatsReader
	core.ServiceStatusReader
	core.FleetReader
	core.LiveMachineLister
}

// State is the shared in-memory state. Every field is a single instance
// built once by NewState and handed to all three apps through the New*Stores
// builders below. The connection registry in particular MUST be shared, since
// Hub writes it while API and Scheduler read it. Lossy on restart by design
// (sessions excepted: they persist in the platform DB); the scheduler's boot
// recovery re-derives in-flight work. See internal/platform/memstate.
type State struct {
	sessions    core.SessionStore
	idemp       *memstate.IdempotencyStore
	authCache   *memstate.RunnerAuthCache
	rateLimiter *memstate.RateLimiter
	wake        *memstate.WakeIndex
	conc        *memstate.ConcurrencyChecker
	registry    *memstate.ConnectionRegistry
	notify      *memstate.NotifyDedup
	firstCycles *memstate.FirstCycles
}

// StateDeps groups the non-state inputs the bundle needs: the platform DB (for the
// persistent session store) and the connection registry's audit/event surfaces
// (taken from Hub's wiring, since Hub is the registry's only writer).
type StateDeps struct {
	PlatformDB    *sql.DB
	Publisher     core.EventPublisher   // registry events (nil disables them)
	Repo          memstate.AuditRepoFor // per-org audit rows (nil disables them)
	ConnectionTTL time.Duration
	Logger        *slog.Logger
}

// NewState builds the shared in-memory state.
func NewState(d StateDeps) *State {
	return &State{
		sessions:    session.NewDBStore(platformsqlc.New(d.PlatformDB), nil),
		idemp:       memstate.NewIdempotencyStore(nil),
		authCache:   memstate.NewRunnerAuthCache(nil),
		rateLimiter: memstate.NewRateLimiter(nil),
		wake:        memstate.NewWakeIndex(),
		conc:        memstate.NewConcurrencyChecker(nil),
		notify:      memstate.NewNotifyDedup(nil),
		firstCycles: memstate.NewFirstCycles(),
		registry: memstate.NewConnectionRegistry(memstate.ConnRegistryDeps{
			Publisher: d.Publisher,
			Repo:      d.Repo,
			TTL:       d.ConnectionTTL,
			Logger:    d.Logger,
		}),
	}
}
