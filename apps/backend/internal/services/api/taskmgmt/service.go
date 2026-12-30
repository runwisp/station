// Package taskmgmt implements the api module's task + nested-schedule +
// nested-trigger use-cases. Schedules and triggers are not standalone
// resources: a task PATCH replaces the full set.
//
// Mutations are transactional: the Repo opens a *sql.Tx, runs task +
// schedules + triggers in one batch, then commits. After the commit,
// schedule events are published on the message bus so the scheduler can wake up.
//
// Hard rule 1 (AGENTS.md): handlers under handlers/tasks never import
// internal/db. They go through the Repo interface defined here.
package taskmgmt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/logobject"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/secretbox"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

// Sentinel errors returned by taskmgmt operations.
var (
	// ErrInvalid wraps every ErrInvalid* below, so a handler maps all of them
	// to 400 with one check and a new one can't fall through to a 500.
	ErrInvalid                = errors.New("taskmgmt: invalid")
	ErrTaskNotFound           = errors.New("taskmgmt: task not found")
	ErrChangeNotFound         = errors.New("taskmgmt: change not found")
	ErrExecutionNotFound      = errors.New("taskmgmt: execution not found")
	ErrInvalidCron            = fmt.Errorf("%w cron expression", ErrInvalid)
	ErrInvalidTimezone        = fmt.Errorf("%w timezone", ErrInvalid)
	ErrRunnerIDImmutable      = errors.New("taskmgmt: runnerId is immutable")
	ErrUnknownRunner          = errors.New("taskmgmt: runner not found")
	ErrUnknownTriggerTarget   = errors.New("taskmgmt: trigger target task not found")
	ErrSelfTrigger            = errors.New("taskmgmt: a task cannot trigger itself")
	ErrInvalidDistribution    = fmt.Errorf("%w distribution", ErrInvalid)
	ErrInvalidConcurrency     = fmt.Errorf("%w concurrency_behavior", ErrInvalid)
	ErrInvalidRestartPolicy   = fmt.Errorf("%w restart_policy", ErrInvalid)
	ErrInvalidRetryBackoff    = fmt.Errorf("%w retry_backoff", ErrInvalid)
	ErrInvalidTriggerCond     = fmt.Errorf("%w trigger condition", ErrInvalid)
	ErrTaskNameConflict       = errors.New("taskmgmt: task name already in use for this runner")
	ErrInvalidRetention       = fmt.Errorf("%w retention configuration", ErrInvalid)
	ErrInvalidCatchUp         = fmt.Errorf("%w catch_up configuration", ErrInvalid)
	ErrInvalidJitter          = fmt.Errorf("%w jitter configuration", ErrInvalid)
	ErrInvalidService         = fmt.Errorf("%w service configuration", ErrInvalid)
	ErrServiceSchedules       = fmt.Errorf("%w: a service runs continuously, so it can't have schedules; remove them first", ErrInvalidService)
	ErrServiceTriggerTarget   = fmt.Errorf("%w: a service runs continuously, so it can't be a trigger target", ErrInvalidService)
	ErrTaskInSync             = errors.New("taskmgmt: task is declared in its runner's runwisp.toml")
	ErrNameInTrash            = errors.New("taskmgmt: a trashed runwisp.toml task holds this name")
	ErrTaskTrashed            = errors.New("taskmgmt: task is in the trash")
	ErrStationDispatchOff     = errors.New("taskmgmt: runner does not accept Station-authored tasks")
	ErrInvalidInputDefinition = fmt.Errorf("%w input definition", ErrInvalid)
	ErrInvalidInputValues     = fmt.Errorf("%w input values", ErrInvalid)
	ErrInvalidFailures        = fmt.Errorf("%w failures list", ErrInvalid)
	ErrInvalidScript          = fmt.Errorf("%w script", ErrInvalid)
	// ErrRunnerCantRun refuses a script on a runner that said it can't run
	// its type.
	ErrRunnerCantRun = errors.New("taskmgmt: runner can't run the script")
)

// Repo is the per-org-DB surface taskmgmt needs. Production wraps
// *orgrepo.Repo (with tx support); tests use a map-backed fake.
type Repo interface {
	// RunInTx may run fn more than once (a retried serialization failure),
	// so fn resets any state it builds outside itself.
	RunInTx(ctx context.Context, fn func(Repo) error) error

	GetRunnerByID(ctx context.Context, id string) (domain.Runner, error)
	UpdateRunner(ctx context.Context, r domain.Runner) (domain.Runner, error)
	// RewindQueuedByRunner makes the runner's slot-waiting pending executions
	// due now, so a concurrency edit takes effect without waiting out the
	// scheduler's queue fallback.
	RewindQueuedByRunner(ctx context.Context, runnerID string, now time.Time) error

	InsertTask(ctx context.Context, t domain.Task) (domain.Task, error)
	UpdateTask(ctx context.Context, t domain.Task) (domain.Task, error)
	GetTaskByID(ctx context.Context, id string) (domain.Task, error)
	GetTaskByRunnerName(ctx context.Context, runnerID, name string) (domain.Task, error)
	SetServiceDesiredState(ctx context.Context, id string, state domain.ServiceDesiredState, restartAt *time.Time) error
	MissedServiceRestarts(ctx context.Context, connectionID string) ([]string, error)
	ListTaskPage(ctx context.Context, f domain.TaskListFilter) ([]domain.Task, error)
	CountTaskPage(ctx context.Context, f domain.TaskListFilter, limit int) (int, error)
	ListUpcoming(ctx context.Context, scope *domain.TaskScope, limit int) ([]domain.UpcomingRun, error)
	TaskRefsByID(ctx context.Context, ids []string) (map[string]string, error)
	ListTasksByRunnerID(ctx context.Context, runnerID string) ([]domain.Task, error)
	ListTasksByName(ctx context.Context, name string) ([]domain.Task, error)
	CountTasks(ctx context.Context) (int64, error)
	NextRunByTask(ctx context.Context, taskIDs []string) (map[string]domain.TaskNextRun, error)
	LatestExecByTask(ctx context.Context, taskIDs []string) (map[string]domain.TaskLatestRun, error)
	DeleteTask(ctx context.Context, id string) error
	ListLogPathsByTask(ctx context.Context, taskID string) ([]string, error)

	InsertSchedule(ctx context.Context, s domain.Schedule) (domain.Schedule, error)
	ListSchedulesByTaskID(ctx context.Context, taskID string) ([]domain.Schedule, error)
	UpdateSchedule(ctx context.Context, s domain.Schedule) (domain.Schedule, error)
	DeleteSchedule(ctx context.Context, id string) error

	InsertTaskTrigger(ctx context.Context, tr domain.TaskTrigger) error
	ListTaskTriggersBySource(ctx context.Context, sourceTaskID string) ([]domain.TaskTrigger, error)
	DeleteTaskTriggersBySource(ctx context.Context, sourceTaskID string) error

	InsertTaskChange(ctx context.Context, c domain.TaskChange, keep int) error
	ListTaskChanges(ctx context.Context, taskIDs []string, limit int) ([]domain.TaskChange, error)
	GetTaskChange(ctx context.Context, taskID, id string) (domain.TaskChange, error)
	// RewriteTaskChanges stores what rewrite makes of each version in the
	// task's history, those it leaves alone (ok false) aside.
	RewriteTaskChanges(ctx context.Context, taskID string, rewrite func(version json.RawMessage) (out json.RawMessage, ok bool)) error

	ListExecutionsByTaskID(ctx context.Context, taskID string, f domain.ExecutionListFilter) ([]domain.Execution, error)
	CountExecutionsFiltered(ctx context.Context, f domain.ExecutionListFilter, limit int) (int, error)
	GetExecutionByID(ctx context.Context, id string) (domain.Execution, error)

	GetOrgLogStorage(ctx context.Context) (domain.LogStorage, error)
	SetOrgLogStorage(ctx context.Context, mode domain.LogStorage) error
	GetOrgRetention(ctx context.Context) (domain.OrgRetention, error)
	SetOrgRetention(ctx context.Context, v domain.OrgRetention) error

	SetRunnerTasksHash(ctx context.Context, runnerID, hash string) error
	GetRunnerTasksHash(ctx context.Context, runnerID string) (string, error)
}

// RepoFor opens a Repo bound to a single org.
type RepoFor = core.RepoFor[Repo]

// Service is the taskmgmt use-case façade.
type Service struct {
	repo      RepoFor
	publisher core.EventPublisher
	// wake is bumped next to every schedule publish (see bumpWake).
	wake *memstate.WakeIndex
	// status reads a service's latest supervisor snapshot from the live
	// registry (never the org DB).
	status   core.ServiceStatusReader
	clock    timex.Clock
	logger   *slog.Logger
	audit    core.AuditRecorder // nil: changes are not audited (see SetAudit)
	archives logobject.ArchiveDeleter
	// secrets seals task secrets (see SetSecrets) and opens them for a
	// service apply; nil refuses secret values.
	secrets *secretbox.Box
	// defaultLogStorage is the deployment default log storage mode.
	defaultLogStorage domain.LogStorage
}

// New constructs a Service.
func New(repo RepoFor, publisher core.EventPublisher, wake *memstate.WakeIndex, status core.ServiceStatusReader, clock timex.Clock, logger *slog.Logger) *Service {
	return &Service{repo: repo, publisher: publisher, wake: wake, status: status, clock: clock, logger: logger}
}

// withRepo opens a per-org Repo, runs fn, then closes the underlying handle.
func (s *Service) withRepo(ctx context.Context, orgID string, fn func(Repo) error) error {
	return core.WithRepo(ctx, s.repo, orgID, fn)
}
