package worker

import (
	"context"
	"log/slog"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/logobject"
	"github.com/runwisp/station-backend/internal/platform/cron"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/metrics"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/services/scheduler/dispatch"
	"github.com/runwisp/station-backend/internal/services/scheduler/terminalize"
	"github.com/runwisp/station-backend/internal/services/scheduler/triggers"
)

// ScheduleRepo is the per-org schedules surface.
type ScheduleRepo interface {
	ListDueSchedules(ctx context.Context, now time.Time, limit int) ([]domain.Schedule, error)
	ListSchedulesNeedingInit(ctx context.Context, limit int) ([]domain.Schedule, error)
	// AdvanceScheduleNextRunAt CASes next_run_at from its previous value (nil
	// for never-seeded rows) to next. rows==0 means a concurrent cycle already
	// advanced the same tick - the caller must treat the tick as handled.
	AdvanceScheduleNextRunAt(ctx context.Context, id string, from *time.Time, next time.Time, updatedAt time.Time) (int64, error)
}

// ExecutionRepo is the per-org executions surface used by the worker. It
// extends dispatch.ExecutionRepo with read methods needed for queue caps,
// pending discovery, and timeout/ack reconciliation.
type ExecutionRepo interface {
	dispatch.ExecutionRepo

	GetExecutionByID(ctx context.Context, id string) (domain.Execution, error)
	ListPendingDue(ctx context.Context, now time.Time, limit int) ([]domain.Execution, error)
	ListRunningExpired(ctx context.Context, now time.Time, limit int) ([]domain.Execution, error)
	ListAckExpired(ctx context.Context, now time.Time, limit int) ([]domain.Execution, error)
	ListActiveByConnection(ctx context.Context, runnerID, connectionID string, limit int) ([]domain.Execution, error)
	// FindPendingRetryChild and ResumeLostExecution undo a connection-lost
	// guess when a reconnecting runner still lists the run (terminalize.Resume).
	FindPendingRetryChild(ctx context.Context, parentID string) (domain.Execution, error)
	ResumeLostExecution(ctx context.Context, id, runnerID, connectionID string, updatedAt time.Time) (int64, error)
	// ClaimDueAlerts returns the active rows whose alert is due, each once.
	ClaimDueAlerts(ctx context.Context, now time.Time, limit int) ([]domain.Execution, error)
	// WakeCandidates reads every time-based duty (schedules included) in one
	// statement for nextWake.
	WakeCandidates(ctx context.Context) (domain.WakeCandidates, error)
	QueueCounts(ctx context.Context, runnerID, taskID string) (domain.QueueCounts, error)
	OldestPendingByRunnerTask(ctx context.Context, runnerID, taskID string) (domain.Execution, error)
	ResetPendingDispatchAfter(ctx context.Context, runnerID string, now time.Time) error
	// AdoptExecutionsByFingerprint re-binds a reconnecting daemon's active
	// executions to its new connection; returns rows moved.
	AdoptExecutionsByFingerprint(ctx context.Context, runnerID, fingerprint, connectionID string, now time.Time) (int64, error)
	// DeferOfflinePendingByRunner pushes a runner's whole due pending backlog
	// out by one offline-backoff step in a single UPDATE; returns rows
	// affected. Rows already at/above maxAttempts are left for the reap path.
	DeferOfflinePendingByRunner(ctx context.Context, runnerID string, now time.Time, maxAttempts int) (int64, error)
	// ActiveConcurrencyCounts returns the per-runner and per-task counts of
	// slot-holding executions (dispatched/running/stopping) - the DB truth
	// the concurrency counters are reconciled against.
	ActiveConcurrencyCounts(ctx context.Context) (runners map[string]int, tasks map[string]int, err error)
	// ListExpiredSoftDeleted returns up to limit soft-deleted rows (retention-
	// evicted or user-trashed alike) whose deleted_at predates cutoff: their
	// IDs and their log paths. HardDeleteExecutionsByIDs then deletes the rows
	// once their archives are gone.
	ListExpiredSoftDeleted(ctx context.Context, cutoffMs int64, limit int) (ids, paths []string, err error)
	HardDeleteExecutionsByIDs(ctx context.Context, ids []string, cutoffMs int64) error
}

// TaskRepo + RunnerRepo are the read surfaces for join lookups. TaskRepo
// also feeds retries and trigger chains, which check the target's runner, and
// the trash purge of tasks a runner's runwisp.toml dropped:
// ListExpiredTrashedTasks returns up to limit tasks trashed before cutoff with
// their runs' log paths, and HardDeleteTrashedTasks deletes them once the
// archives are gone.
type TaskRepo interface {
	triggers.TaskRepo
	// GetTaskByRunnerName resolves a TOML-synced service, which its daemon
	// reports by name (service alerts).
	GetTaskByRunnerName(ctx context.Context, runnerID, name string) (domain.Task, error)
	ListExpiredTrashedTasks(ctx context.Context, cutoffMs int64, limit int) (ids, paths []string, err error)
	HardDeleteTrashedTasks(ctx context.Context, ids []string, cutoffMs int64) error
}

type RunnerRepo interface {
	GetRunnerByID(ctx context.Context, id string) (domain.Runner, error)
}

// RunnerConnectionRepo is the runner connection history the scheduler reads
// when a runner connects and after a restart.
type RunnerConnectionRepo interface {
	ListRunnerConnectionsByRunnerID(ctx context.Context, runnerID string) ([]domain.RunnerConnection, error)
	ListOpenRunnerConnections(ctx context.Context, before time.Time) ([]domain.RunnerConnection, error)
	ListUnalertedClosedRunnerConnections(ctx context.Context, since, before time.Time) ([]domain.RunnerConnection, error)
	MarkRunnerConnectionDisconnected(ctx context.Context, connectionID string, at time.Time, reason string) error
}

// RetentionInserter is retention.Inserter's surface: InsertCapped for cron
// fires, Insert for the rest.
type RetentionInserter = triggers.RetentionInserter

// OrgRepos bundles all per-org repos for one cycle. Construction is the
// RepoFactory's responsibility; the worker just consumes the bundle.
type OrgRepos struct {
	Schedules  ScheduleRepo
	Tasks      TaskRepo
	Runners    RunnerRepo
	Executions ExecutionRepo
	Triggers   triggers.TaskTriggerRepo
	Inserter   RetentionInserter
	Routes     terminalize.RouteChecker // optional; nil always notifies
	Settings   OrgSettingsRepo          // optional; nil = no org setting
	// Connections is not used by the worker itself, only by the runner
	// connect/disconnect handlers that share the bundle.
	Connections RunnerConnectionRepo
	// CheckIns turns overdue check-in machines missed. Optional; nil skips.
	CheckIns CheckInRepo
}

// CheckInRepo is the check-ins surface: the machines past their deadline,
// moving them to the next, and what their missed pings alert about.
type CheckInRepo interface {
	// RunInTx may run fn more than once (a retried serialization failure).
	RunInTx(ctx context.Context, fn func(CheckInRepo) error) error
	ListDueCheckInHosts(ctx context.Context, now time.Time, limit int) ([]domain.CheckInHost, error)
	CheckInsByName(ctx context.Context, names []string) ([]domain.CheckIn, error)
	AdvanceCheckInHost(ctx context.Context, h domain.CheckInHost, missed bool, expected, due *time.Time) (bool, error)
	MachineCheckIns(ctx context.Context, host string) ([]string, error)
	MarkMachinesDown(ctx context.Context, hosts []string) ([]domain.DownCheckIn, error)
	MarkCheckInHostsAlerted(ctx context.Context, name string, hosts []string) error
	CountCheckInHosts(ctx context.Context, name string) (stored, joined, alerted int, err error)
	ResolveNotifications(ctx context.Context, taskID, runnerID, taskName string, kinds []string, at time.Time) error
}

// OrgSettingsRepo reads the org-wide preferences dispatch needs.
type OrgSettingsRepo interface {
	// GetOrgLogStorage returns "" when the org never picked a mode.
	GetOrgLogStorage(ctx context.Context) (domain.LogStorage, error)
}

// RepoFactory opens an org DB and returns the bundle plus a close hook.
type RepoFactory interface {
	Open(ctx context.Context, orgID string) (OrgRepos, func(), error)
}

// Deps groups Worker constructor arguments.
type Deps struct {
	Wake        *memstate.WakeIndex
	Concurrency *memstate.ConcurrencyChecker
	Publisher   core.EventPublisher
	// Archives deletes purged executions' log archives. Nil deletes nothing.
	Archives     logobject.ArchiveDeleter
	Repos        RepoFactory
	Dispatcher   *dispatch.Dispatcher
	Terminalizer *terminalize.Terminalizer
	Cron         *cron.Evaluator
	Clock        timex.Clock
	Logger       *slog.Logger
	Metrics      *metrics.Registry
	// DisconnectGrace is how long after an org's first cycle in this process
	// the worker leaves lapsed ack/stop and run deadlines alone, so daemons get
	// the same chance to reconnect as after a dropped socket (see
	// memstate.FirstCycles). Zero reconciles from the first cycle.
	DisconnectGrace time.Duration
	// FirstCycles holds that per-org memory. Nil uses a private in-memory one.
	FirstCycles *memstate.FirstCycles
	// SweepUnseenConnections reconciles the org's connections this process
	// never saw, the ones made before firstCycle and not live now: each is
	// handled like a disconnect past its grace. The worker calls it once per
	// org, at the org's first cycle at or after firstCycle + DisconnectGrace,
	// and again on the next cycle if it errors. Nil skips the sweep.
	SweepUnseenConnections func(ctx context.Context, orgID string, firstCycle time.Time) error
	// PurgeOrg runs before a claimed org's cycle. purged=false runs the cycle;
	// otherwise the org was being deleted: on success the worker drops it from
	// the wake index and its memory, on error it retries after WakeRetry.
	// Nil skips it.
	PurgeOrg func(ctx context.Context, orgID string) (purged bool, err error)
	// LogIndexCheck is told after a purge deleted runs of the org, whose log
	// index rows cascaded with them, so the index repacks the shards that
	// lost too many. Nil skips it.
	LogIndexCheck func(orgID string)
	// Downtime is the last time the station was down, up to now; zero times
	// when it wasn't. A check-in due then isn't missed. Nil: never down.
	Downtime func(now time.Time) (from, until time.Time)
	// Tunables. Zero values fall back to package defaults.
	SleepIdle        time.Duration // default 5s
	ClaimMax         int           // default 1
	MaxAckRedispatch int           // default timeouts.MaxAckRedispatch
}
