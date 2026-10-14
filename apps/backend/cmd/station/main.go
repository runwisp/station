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

