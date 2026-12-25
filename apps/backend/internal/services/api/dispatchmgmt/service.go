// Package dispatchmgmt implements the api module's execution operations:
// the manual-dispatch and manual-stop write-path use-cases (service.go) plus
// the execution read queries: status, timeline, log download (query.go). The
// write path publishes ExecutionEnqueueCmd and the stop intent onto the
// dispatch work queue and validates inputs against the per-org DB so
// missing runners/tasks surface as 404s before the publish.
//
// Handlers under handlers/executions never import internal/db. They go through the Repo interface defined here.
package dispatchmgmt

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/services/api/auditlog"
)

// Sentinel errors. Handlers map them to HTTP status codes; tests assert via
// errors.Is.
var (
	ErrRunnerNotFound = errors.New("dispatchmgmt: runner not found")
	ErrTaskNotFound   = errors.New("dispatchmgmt: task not found")
	// ErrExecutionNotFound wraps core.ErrNotFound so transport packages that
	// can't import this one (the SSE log stream) still recognise it.
	ErrExecutionNotFound       = fmt.Errorf("dispatchmgmt: execution not found: %w", core.ErrNotFound)
	ErrTaskRunnerMismatch      = errors.New("dispatchmgmt: task does not belong to runner")
	ErrTaskOutOfSync           = errors.New("dispatchmgmt: task no longer in runner config")
	ErrRunnerDisabled          = errors.New("dispatchmgmt: runner is disabled")
	ErrCannotDispatchService   = errors.New("dispatchmgmt: service tasks cannot be dispatched as one-off executions")
	ErrExecutionRunnerMismatch = errors.New("dispatchmgmt: execution does not belong to runner")
	ErrLogNotAvailable         = errors.New("dispatchmgmt: log archive not available")
	ErrInvalidInputValues      = errors.New("dispatchmgmt: invalid input values")
	// ErrRunnerCantRun refuses a run no live daemon of its runner can run.
	ErrRunnerCantRun = errors.New("dispatchmgmt: runner can't run the task")
)

// Repo is the per-org-DB surface dispatchmgmt depends on. Reads back the
// dispatch/stop write-path plus the soft-delete/restore metadata mutations
// (those write the org DB directly: they touch only the deleted_at tombstone
// on already-terminal rows, never lifecycle state the scheduler owns).
type Repo interface {
	GetRunnerByID(ctx context.Context, id string) (domain.Runner, error)
	GetTaskByID(ctx context.Context, id string) (domain.Task, error)
	GetTaskByRunnerName(ctx context.Context, runnerID, name string) (domain.Task, error)
	GetExecutionByID(ctx context.Context, id string) (domain.Execution, error)
	// ExecutionIDByIdempotencyKey returns core.ErrNotFound for an unused key.
	ExecutionIDByIdempotencyKey(ctx context.Context, taskID, key string) (string, error)
	ListExecutionEventsByExecution(ctx context.Context, executionID string) ([]domain.ExecutionEvent, error)
	ListExecutions(ctx context.Context, f domain.ExecutionListFilter) ([]domain.Execution, error)
	CountExecutionsFiltered(ctx context.Context, f domain.ExecutionListFilter, limit int) (int, error)
	SummarizeExecutions(ctx context.Context, since time.Time, f domain.ExecutionSummaryFilter) (domain.ExecutionSummary, error)
	CountExecutionsByHour(ctx context.Context, since time.Time, f domain.ExecutionSummaryFilter) ([]domain.ExecutionHour, error)
	ListExecutionsByTaskID(ctx context.Context, taskID string, f domain.ExecutionListFilter) ([]domain.Execution, error)
	SoftDeleteExecution(ctx context.Context, id string, now time.Time) (bool, error)
	RestoreExecution(ctx context.Context, id string, now time.Time) (bool, error)
	// SetExecutionStoppedBy records who asked to stop an active execution
	// (false: terminal, absent, or already recorded). Like the soft-delete
	// tombstone it is metadata the scheduler never reads.
	SetExecutionStoppedBy(ctx context.Context, id, userID string) (bool, error)
	// StreamServiceExecutionLog points an active service run's log_path at
	// its chunk prefix (false: not an active service run, or it holds
	// another log_path). The scheduler's writes keep or replace it.
	StreamServiceExecutionLog(ctx context.Context, id, prefix string) (bool, error)
	// GetOrgLogStorage returns the org's log storage mode, "" when it never
	// picked one.
	GetOrgLogStorage(ctx context.Context) (domain.LogStorage, error)
}

// RepoFor opens a Repo bound to a single org.
type RepoFor = core.RepoFor[Repo]

// Publisher publishes an at-least-once message onto the dispatch work queue.
type Publisher interface {
	PublishEnqueueCmd(ctx context.Context, orgID string, cmd msg.ExecutionEnqueueCmd) error
	// PublishReport queues the stop path's "stopping" intent for the
	// scheduler. Nothing else would
	// reconcile a lost one: the best-effort update can be dropped by a full
	// subscriber mailbox.
	PublishReport(ctx context.Context, orgID string, ev msg.ExecutionUpdateEvent) error
}

// LogURLIssuer is the narrow surface dispatchmgmt needs from the log store:
// download URLs, the upload URLs runners ask for, listing, and reads for log
// search. Defined
// locally to avoid a hard dependency on the concrete package shape.
type LogURLIssuer interface {
	PresignGetByKey(ctx context.Context, key string, ttl time.Duration) (string, error)
	PresignPutByKey(ctx context.Context, key string, ttl time.Duration) (string, error)
	ListKeys(ctx context.Context, prefix string) ([]string, error)
	OpenKey(ctx context.Context, key string) (io.ReadCloser, error)
}

// Service is the dispatchmgmt use-case façade.
type Service struct {
	repo      RepoFor
	publisher Publisher
	events    core.EventPublisher
	urlIssuer LogURLIssuer
	// defaultLogStorage is the deployment default log storage mode.
	defaultLogStorage domain.LogStorage
	wake              *memstate.WakeIndex
	clock             timex.Clock
	audit             core.AuditRecorder
	live              core.LiveConnectionLister

	searchMu sync.Mutex
	searches map[string]chan struct{} // org -> its stored-log scan slots (logsearch.go)
	logger   *slog.Logger
}

// Deps groups Service constructor arguments.
type Deps struct {
	Repo      RepoFor
	Publisher Publisher
	// Events fires the best-effort twin of each queued stop intent (see
	// publishUpdate) so SSE viewers converge without waiting on the queue.
	Events    core.EventPublisher
	URLIssuer LogURLIssuer
	// DefaultLogStorage applies when neither a task nor its org picked a log
	// storage mode; "" means archive.
	DefaultLogStorage domain.LogStorage
	// Wake (optional) is bumped after a bulk soft-delete so the scheduler
	// re-parks the org with the trashed rows' purge deadline.
	Wake  *memstate.WakeIndex
	Clock timex.Clock
	// Audit (optional) records manual runs and stops in the audit log.
	Audit core.AuditRecorder
	// Live (optional) is the live registry: a run no connected daemon of
	// its runner can run is refused up front.
	Live   core.LiveConnectionLister
	Logger *slog.Logger
}

// New constructs a Service.
func New(d Deps) *Service {
	return &Service{
		repo:              d.Repo,
		publisher:         d.Publisher,
		events:            d.Events,
		urlIssuer:         d.URLIssuer,
		defaultLogStorage: d.DefaultLogStorage,
		wake:              d.Wake,
		clock:             d.Clock,
		audit:             d.Audit,
		live:              d.Live,
		logger:            cmp.Or(d.Logger, slog.Default()),
	}
}

// DispatchInput captures the manual-dispatch payload.
type DispatchInput struct {
	OrgID          string
	RunnerID       string
	TaskID         string
	InputValues    map[string]string
	Priority       int
	IdempotencyKey string
}

// Dispatch validates the runner+task (in.TaskID is the task's id, or else its
// name on the runner), mints the execution ID, and publishes
// ExecutionEnqueueCmd. The scheduler-side enqueue subscriber inserts the
// pending row under that ID (and dedups redeliveries on it) and bumps wake.
// Returning the ID lets the dashboard navigate to the execution page before
// the async insert lands.
func (s *Service) Dispatch(ctx context.Context, in DispatchInput) (string, error) {
	var task domain.Task
	var existing string
	if err := s.withRepo(ctx, in.OrgID, func(repo Repo) error {
		runner, err := repo.GetRunnerByID(ctx, in.RunnerID)
		if err != nil {
			return core.NotFoundAs(err, ErrRunnerNotFound)
		}
		task, err = resolveTask(ctx, repo, in.RunnerID, in.TaskID)
		if err != nil {
			return core.NotFoundAs(err, ErrTaskNotFound)
		}
		if task.RunnerID != in.RunnerID {
			return ErrTaskRunnerMismatch
		}
		// A repeated request normally gets its first answer replayed from
		// memory. After a restart only the run itself remembers its key, and it
		// is still the answer: a second run with the key is never created.
		if in.IdempotencyKey != "" {
			existing, err = repo.ExecutionIDByIdempotencyKey(ctx, task.ID, in.IdempotencyKey)
			if err == nil {
				return nil
			}
			if !errors.Is(err, core.ErrNotFound) {
				return err
			}
		}
		if err := canStart(task); err != nil {
			return err
		}
		// A disabled runner is paused: it starts nothing new until enabled.
		if !runner.Enabled {
			return ErrRunnerDisabled
		}
		return nil
	}); err != nil {
		return "", err
	}
	if existing != "" {
		return existing, nil
	}
	if why := s.cantRun(in.OrgID, in.RunnerID, task.Script); why != "" {
		return "", fmt.Errorf("%w: runner %s %s", ErrRunnerCantRun, in.RunnerID, why)
	}

	// The daemon runs every input value as an environment variable of the
	// process, so a caller who may only run the task must not pick names the
	// task manager didn't declare (LD_PRELOAD, PATH, GIT_SSH_COMMAND, ...).
	// An undeclared key equal to the task's own value is a no-op, and lets a
	// run page's Rerun send back the run's merged values.
	for name, v := range in.InputValues {
		if _, declared := task.InputDefinition[name]; declared {
			continue
		}
		if own, ok := task.InputValues[name]; !ok || own != v {
			return "", fmt.Errorf("%w: %q is not a parameter of this task", ErrInvalidInputValues, name)
		}
	}
	merged := domain.MergeInputValues(task.InputValues, in.InputValues)
	if err := task.InputDefinition.ValidateValues(merged); err != nil {
		return "", fmt.Errorf("%w: %w", ErrInvalidInputValues, err)
	}
	if missing := task.InputDefinition.MissingRequired(merged); len(missing) > 0 {
		return "", fmt.Errorf("%w: missing required parameter(s): %s", ErrInvalidInputValues, strings.Join(missing, ", "))
	}

	executionID := ulid.Make().String()
	cmd := msg.ExecutionEnqueueCmd{
		OrgID:          in.OrgID,
		ExecutionID:    executionID,
		TaskID:         task.ID,
		TriggeredBy:    string(domain.TriggerManual),
		IdempotencyKey: in.IdempotencyKey,
		InputValues:    merged,
		Priority:       in.Priority,
		RequestedAt:    s.clock.Now().UTC(),
		UserID:         actorUserID(ctx),
	}
	if err := s.publisher.PublishEnqueueCmd(ctx, in.OrgID, cmd); err != nil {
		return "", fmt.Errorf("dispatchmgmt: publish enqueue: %w", err)
	}
	s.record(ctx, in.OrgID, domain.AuditEntry{
		Action: "run.start", TargetKind: "run", TargetID: executionID, TargetName: task.Name,
		Details: map[string]any{"taskId": task.ID},
	})
	return executionID, nil
}

// cantRun is why no live daemon of the runner can run script ("" when one
// can): each lacks its type's backend, so the hub would refuse the dispatch
// and the run end rejected. An offline runner is left to queue, as it may
// come back able to.
func (s *Service) cantRun(orgID, runnerID string, script json.RawMessage) string {
	typ := domain.ScriptType(script)
	if s.live == nil || typ == "" {
		return ""
	}
	why := ""
	for _, c := range s.live.ListForOrg(orgID, runnerID) {
		ok, reason := c.Feature(domain.FeatureExecPrefix + typ)
		if ok {
			return ""
		}
		if why == "" {
			why = fmt.Sprintf("can't run %s scripts: %s", typ, reason)
		}
	}
	return why
}

// canStart refuses a run of a task that can't start one (domain.Task.CanStartRuns),
// with a reason the dashboard can show. A disabled task still runs when asked. Trashed: removed/renamed in the
// runner's TOML, so a run would dispatch a config reference the runner can no
// longer resolve.
//
// A service is an always-on workload the daemon supervises; it is never a
// one-off execution. Dispatching one anyway makes the daemon's supervisor
// reject the run ("no free instance slots"), a confusing CONFLICT surfaced as
// a failed execution. It is driven via start/stop/restart (ControlService).
func canStart(task domain.Task) error {
	switch {
	case task.Kind.IsService():
		return ErrCannotDispatchService
	case task.Trashed():
		return ErrTaskOutOfSync
	case task.NoManualTrigger:
		return core.ErrManualTriggerOff
	}
	return nil
}

// StopInput captures the manual-stop payload.
type StopInput struct {
	OrgID       string
	RunnerID    string
	ExecutionID string
	Reason      string
}

// StopOutcome describes what the service did. The handler maps it to the
// right HTTP status: Stopped/Abandoned → 202, NoOp → 204.
type StopOutcome int

const (
	// StopOutcomeStopped means the stop intent was published: the scheduler
	// ends a pending row itself, or sends the runner the stop.
	StopOutcomeStopped StopOutcome = iota
	// StopOutcomeNoOp means the execution is already terminal: nothing to do.
	StopOutcomeNoOp
)

// Stop validates the execution belongs to the runner, then converges the row
// toward terminal without writing the org DB directly (the statewriter owns execution rows):
//
//   - already terminal → StopOutcomeNoOp (nothing published), unless it
//     ended crashed/connection-lost: its runner may still be running it.
//   - otherwise → the "stopping" intent (StopOutcomeStopped); see convergeStop.
func (s *Service) Stop(ctx context.Context, in StopInput) (StopOutcome, error) {
	exec, err := core.Query(ctx, s.repo, in.OrgID, func(repo Repo) (domain.Execution, error) {
		return requireOwnedExecution(ctx, repo, in.RunnerID, in.ExecutionID)
	})
	if err != nil {
		return StopOutcomeNoOp, err
	}

	// A run ended on a disconnect may still be running on its runner, so
	// the stop still goes out (the scheduler's stopLost).
	if exec.Status.IsTerminal() && !exec.EndedOnDisconnect() {
		return StopOutcomeNoOp, nil
	}

	if err := s.convergeStop(ctx, in.OrgID, exec, in.Reason); err != nil {
		return StopOutcomeNoOp, err
	}
	entry := domain.AuditEntry{
		Action: "run.stop", TargetKind: "run", TargetID: exec.ID,
		Details: map[string]any{"taskId": exec.TaskID},
	}
	// The number the run page shows; the dashboard falls back to the id.
	if exec.TaskCounter > 0 {
		entry.TargetName = fmt.Sprintf("Run #%d", exec.TaskCounter)
	}
	s.record(ctx, in.OrgID, entry)
	return StopOutcomeStopped, nil
}

// convergeStop publishes the "stopping" intent carrying the reason for one
// active execution. Shared by the single Stop and BulkCancel. The API never
// sends cmd.execution.stop itself: a pending row has nothing to stop on the
// runner (the daemon would answer not_found and the row would end
// err/rejected), and only the scheduler can tell pending from dispatched
// without racing the dispatcher.
//
// The intent goes out whether or not the runner is connected right now. A
// daemon keeps its runs across a reconnect, so ending the row here when its
// socket is momentarily gone (a network blip, a station restart) would leave
// the process running with its concurrency slot freed. The stop command
// waits for the daemon to reconnect, and the stop deadline ends the row
// stopped/abandoned if it never does.
//
// The caller must have already excluded terminal executions (except a
// crashed/connection-lost one, see Stop).
func (s *Service) convergeStop(ctx context.Context, orgID string, exec domain.Execution, reason string) error {
	// Who stopped it is written here, before the intent is published: once
	// published, the scheduler may end the row before a later write could
	// still match an active row.
	if userID := actorUserID(ctx); userID != "" {
		if err := s.withRepo(ctx, orgID, func(repo Repo) error {
			_, err := repo.SetExecutionStoppedBy(ctx, exec.ID, userID)
			return err
		}); err != nil {
			return fmt.Errorf("dispatchmgmt: record stopping user: %w", err)
		}
	}
	return s.publishUpdate(ctx, orgID, exec.ID, msg.ExecutionUpdateEvent{
		OrgID:       orgID,
		ExecutionID: exec.ID,
		Status:      string(domain.ExecutionStatusStopping),
		EndReason:   stopReasonOrDefault(reason),
	})
}

// publishUpdate queues the state intent for the scheduler (the copy that
// must land), then fires the best-effort execution:update on the
// per-execution topic for SSE viewers. The statewriter applies both through
// guarded UPDATEs, so whichever arrives second is a no-op. A nil events
// publisher (gen-openapi / minimal tests) skips the best-effort copy.
func (s *Service) publishUpdate(ctx context.Context, orgID, executionID string, ev msg.ExecutionUpdateEvent) error {
	if err := s.publisher.PublishReport(ctx, orgID, ev); err != nil {
		return fmt.Errorf("dispatchmgmt: publish report: %w", err)
	}
	if s.events == nil {
		return nil
	}
	if err := s.events.Publish(ctx, msg.TopicExecutionUpdate(orgID, executionID), ev); err != nil {
		return fmt.Errorf("dispatchmgmt: publish update: %w", err)
	}
	return nil
}

func stopReasonOrDefault(s string) string {
	if s == "" {
		return string(domain.EndReasonManualStop)
	}
	return s
}

// withRepo opens a per-org Repo, runs fn, then closes the underlying handle.
func (s *Service) withRepo(ctx context.Context, orgID string, fn func(Repo) error) error {
	return core.WithRepo(ctx, s.repo, orgID, fn)
}

// requireRunner returns ErrRunnerNotFound if the runner row is absent; other
// errors pass through. Shared ownership gate for every runner-scoped use-case.
func requireRunner(ctx context.Context, repo Repo, runnerID string) error {
	if _, err := repo.GetRunnerByID(ctx, runnerID); err != nil {
		return core.NotFoundAs(err, ErrRunnerNotFound)
	}
	return nil
}

// getExecution fetches an execution, mapping not-found to ErrExecutionNotFound.
func getExecution(ctx context.Context, repo Repo, executionID string) (domain.Execution, error) {
	exec, err := repo.GetExecutionByID(ctx, executionID)
	if err != nil {
		return domain.Execution{}, core.NotFoundAs(err, ErrExecutionNotFound)
	}
	return exec, nil
}

// requireOwnedExecution validates the runner exists and the execution belongs
// to it, returning the execution. It is the shared ownership gate for the
// runner-scoped execution reads (events, log download) and stop.
func requireOwnedExecution(ctx context.Context, repo Repo, runnerID, executionID string) (domain.Execution, error) {
	if err := requireRunner(ctx, repo, runnerID); err != nil {
		return domain.Execution{}, err
	}
	exec, err := getExecution(ctx, repo, executionID)
	if err != nil {
		return domain.Execution{}, err
	}
	if exec.RunnerID != runnerID {
		return domain.Execution{}, ErrExecutionRunnerMismatch
	}
	return exec, nil
}

// actorUserID is the user behind ctx's request ("" for none).
func actorUserID(ctx context.Context) string {
	userID, _, _ := auditlog.Actor(ctx)
	return userID
}

// record writes an audit event when an audit log is wired.
func (s *Service) record(ctx context.Context, orgID string, e domain.AuditEntry) {
	if s.audit != nil {
		s.audit.Record(ctx, orgID, e)
	}
}
