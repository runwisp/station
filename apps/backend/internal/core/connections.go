package core

import (
	"context"

	"github.com/runwisp/station-backend/internal/domain"
)

// LiveConnectionLister is the read-only slice of the live registry
// (memstate.ConnectionRegistry): list the live WS connections for an org's
// runner. Served from the live registry, never the org DB. It is the single
// narrow surface every API read path consumes (execution liveness, runner
// live-connections, dispatch-stop targeting) so those callers can't
// accidentally gain write access to the registry.
type LiveConnectionLister interface {
	// ListForOrg returns every live connection for an org's runner.
	ListForOrg(ctx context.Context, orgID, runnerID string) ([]domain.RunnerConnection, error)
}

// FleetReader is what the live registry knows of an org's runners beyond one
// runner's connections: which are online, and their services that are up.
type FleetReader interface {
	OnlineRunners(ctx context.Context, orgID string) ([]string, error)
	RunningServices(ctx context.Context, orgID, runnerID string) (int, error)
}

// RunDaemonReader returns the daemon an execution's row records as having run
// it: the connection it was dispatched on and that daemon's fingerprint, both
// empty for a run never dispatched.
type RunDaemonReader interface {
	RunDaemon(ctx context.Context, orgID, executionID string) (connID, fingerprint string, err error)
}

// SystemStatsReader returns the latest snapshot of each of a runner's live
// connections that reported one, newest connection first; empty when none did
// (offline, or a daemon that sends none). The API read path consumes this: the live
// registry only, never the org DB.
type SystemStatsReader interface {
	ListSystemStats(ctx context.Context, orgID, runnerID string) ([]domain.SystemStats, error)
}

// ServiceStatusReader returns a service's latest snapshot, or ok=false when none
// is present (never reported, or TTL'd out after the runner went quiet). The API
// read path consumes this: the live registry only, never the org DB.
type ServiceStatusReader interface {
	GetServiceStatus(ctx context.Context, orgID, runnerID, taskID string) (st domain.ServiceStatus, ok bool, err error)
}
