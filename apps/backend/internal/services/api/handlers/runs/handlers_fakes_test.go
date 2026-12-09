package runshandlers_test

import (
	"context"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/testutil"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/services/api/dispatchmgmt"
	"github.com/runwisp/station-backend/internal/services/api/logreplay"
	"github.com/runwisp/station-backend/internal/services/api/logsearch"
)

// fakeStore is an in-memory backing store for the dispatchmgmt.Repo.
type fakeStore struct {
	mu         sync.Mutex
	runners    map[string]domain.Runner
	tasks      map[string]domain.Task
	executions map[string]domain.Execution
	events     map[string][]domain.ExecutionEvent
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		runners:    map[string]domain.Runner{},
		tasks:      map[string]domain.Task{},
		executions: map[string]domain.Execution{},
		events:     map[string][]domain.ExecutionEvent{},
	}
}

type fakeRepo struct{ s *fakeStore }

func (r *fakeRepo) GetOrgLogStorage(context.Context) (domain.LogStorage, error) { return "", nil }

func (r *fakeRepo) GetRunnerByID(_ context.Context, id string) (domain.Runner, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	v, ok := r.s.runners[id]
	if !ok {
		return domain.Runner{}, core.ErrNotFound
	}
	return v, nil
}

func (r *fakeRepo) GetTaskByID(_ context.Context, id string) (domain.Task, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	v, ok := r.s.tasks[id]
	if !ok {
		return domain.Task{}, core.ErrNotFound
	}
	return v, nil
}

func (r *fakeRepo) GetTaskByRunnerName(_ context.Context, runnerID, name string) (domain.Task, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	for _, v := range r.s.tasks {
		if v.RunnerID == runnerID && v.Name == name {
			return v, nil
		}
	}
	return domain.Task{}, core.ErrNotFound
}

func (r *fakeRepo) GetExecutionByID(_ context.Context, id string) (domain.Execution, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	v, ok := r.s.executions[id]
	if !ok {
		return domain.Execution{}, core.ErrNotFound
	}
	return v, nil
}

func (r *fakeRepo) ListExecutionEventsByExecution(_ context.Context, executionID string) ([]domain.ExecutionEvent, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	return append([]domain.ExecutionEvent(nil), r.s.events[executionID]...), nil
}

// matching mirrors the org-wide list's runner/task/status narrowing (the SQL
// itself is covered by the orgrepo tests).
func (r *fakeRepo) matching(f domain.ExecutionListFilter) []domain.Execution {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	out := make([]domain.Execution, 0, len(r.s.executions))
	for _, e := range r.s.executions {
		if (f.RunnerID != "" && e.RunnerID != f.RunnerID) ||
			(f.TaskID != "" && e.TaskID != f.TaskID) ||
			(f.Status != "" && string(e.Status) != f.Status) {
			continue
		}
		out = append(out, e)
	}
	// Newest first by ID (ULIDs sort lexicographically by creation time),
	// mirroring the SQL "ORDER BY id DESC".
	sort.Slice(out, func(i, j int) bool { return out[i].ID > out[j].ID })
	return out
}

func (r *fakeRepo) ListExecutions(_ context.Context, f domain.ExecutionListFilter) ([]domain.Execution, error) {
	return testutil.PageExecutions(r.matching(f), f), nil
}

func (r *fakeRepo) CountExecutionsFiltered(_ context.Context, f domain.ExecutionListFilter, limit int) (int, error) {
	return min(len(r.matching(f)), limit), nil
}

func (r *fakeRepo) SummarizeExecutions(_ context.Context, _ time.Time, f domain.ExecutionSummaryFilter) (domain.ExecutionSummary, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	var s domain.ExecutionSummary
	var totalSuccessMs int64
	for _, e := range r.s.executions {
		if e.DeletedAt != nil || (len(f.TaskIDs) > 0 && !slices.Contains(f.TaskIDs, e.TaskID)) || (f.RunnerID != "" && e.RunnerID != f.RunnerID) ||
			(f.Scope != nil && !slices.Contains(f.Scope.TaskIDs, e.TaskID) && !slices.Contains(f.Scope.RunnerIDs, e.RunnerID)) {
			continue
		}
		s.Total++
		switch e.Status {
		case "ok":
			s.Succeeded++
			if e.StartedAt != nil && e.FinishedAt != nil {
				totalSuccessMs += e.FinishedAt.Sub(*e.StartedAt).Milliseconds()
			}
		case "err", "timeout", "crashed":
			s.Failed++
			if e.FinishedAt != nil && (s.LastFailureAt == nil || e.FinishedAt.After(*s.LastFailureAt)) {
				s.LastFailureAt = e.FinishedAt
			}
		case "dispatched", "running", "stopping":
			s.Active++
		case "pending":
			s.Pending++
		}
	}
	if s.Succeeded > 0 {
		avg := totalSuccessMs / s.Succeeded
		s.AvgSuccessDurationMs = &avg
	}
	return s, nil
}

func (r *fakeRepo) CountExecutionsByHour(context.Context, time.Time, domain.ExecutionSummaryFilter) ([]domain.ExecutionHour, error) {
	return nil, nil
}

func (r *fakeRepo) ListExecutionsByTaskID(_ context.Context, taskID string, f domain.ExecutionListFilter) ([]domain.Execution, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	out := make([]domain.Execution, 0)
	for _, e := range r.s.executions {
		if e.TaskID == taskID && e.DeletedAt == nil {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID > out[j].ID })
	return testutil.PageExecutions(out, f), nil
}

func (r *fakeRepo) SoftDeleteExecution(_ context.Context, id string, now time.Time) (bool, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	e, ok := r.s.executions[id]
	if !ok || e.DeletedAt != nil || !e.Status.IsTerminal() {
		return false, nil
	}
	e.DeletedAt = &now
	r.s.executions[id] = e
	return true, nil
}

func (r *fakeRepo) RestoreExecution(_ context.Context, id string, _ time.Time) (bool, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	e, ok := r.s.executions[id]
	if !ok || e.DeletedAt == nil {
		return false, nil
	}
	e.DeletedAt = nil
	r.s.executions[id] = e
	return true, nil
}

func (r *fakeRepo) SetExecutionStoppedBy(_ context.Context, id, userID string) (bool, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	e, ok := r.s.executions[id]
	if !ok || e.Status.IsTerminal() || e.StoppedByUserID != nil {
		return false, nil
	}
	e.StoppedByUserID = &userID
	r.s.executions[id] = e
	return true, nil
}

func (r *fakeRepo) StreamServiceExecutionLog(context.Context, string, string) (bool, error) {
	return false, nil
}

type fakeRepoFor struct {
	mu     sync.Mutex
	stores map[string]*fakeStore
}

func newFakeRepoFor() *fakeRepoFor { return &fakeRepoFor{stores: map[string]*fakeStore{}} }

func (f *fakeRepoFor) Open(_ context.Context, orgID string) (dispatchmgmt.Repo, func(), error) {
	f.mu.Lock()
	s, ok := f.stores[orgID]
	if !ok {
		s = newFakeStore()
		f.stores[orgID] = s
	}
	f.mu.Unlock()
	return &fakeRepo{s: s}, func() {}, nil
}

// fakeRegistry returns the live connections seeded per runner. Stop resolves
// liveness via ListForOrg (any live conn for the runner), not a stored conn id.
type fakeRegistry struct {
	mu    sync.Mutex
	conns map[string][]domain.RunnerConnection // runnerID -> live conns
}

func newFakeRegistry() *fakeRegistry {
	return &fakeRegistry{conns: map[string][]domain.RunnerConnection{}}
}

func (r *fakeRegistry) put(c domain.RunnerConnection) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.conns[c.RunnerID] = append(r.conns[c.RunnerID], c)
}

func (r *fakeRegistry) ListForOrg(_ context.Context, _, runnerID string) ([]domain.RunnerConnection, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]domain.RunnerConnection(nil), r.conns[runnerID]...), nil
}

// fakeEvents captures execution:update events the Stop path publishes.
type fakeEvents struct {
	mu    sync.Mutex
	calls []fakeEvent
}

type fakeEvent struct {
	topic string
	ev    msg.ExecutionUpdateEvent
}

func (e *fakeEvents) Publish(_ context.Context, topic string, payload any) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	ev, _ := payload.(msg.ExecutionUpdateEvent)
	e.calls = append(e.calls, fakeEvent{topic: topic, ev: ev})
	return nil
}

func (e *fakeEvents) snapshot() []fakeEvent {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]fakeEvent, len(e.calls))
	copy(out, e.calls)
	return out
}

// fakePublisher captures every publish call.
type fakePublisher struct {
	mu       sync.Mutex
	enqueues []msg.ExecutionEnqueueCmd
	reports  []msg.ExecutionUpdateEvent
	enqErr   error
}

func (p *fakePublisher) PublishEnqueueCmd(_ context.Context, _ string, cmd msg.ExecutionEnqueueCmd) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.enqErr != nil {
		return p.enqErr
	}
	p.enqueues = append(p.enqueues, cmd)
	return nil
}

func (p *fakePublisher) PublishReport(_ context.Context, _ string, ev msg.ExecutionUpdateEvent) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.reports = append(p.reports, ev)
	return nil
}

// stubReplayer answers Replay calls with a canned page (or error) and
// records the inputs it saw.
type stubReplayer struct {
	mu     sync.Mutex
	inputs []logreplay.Input
	page   logreplay.Page
	err    error
}

func (r *stubReplayer) Replay(_ context.Context, in logreplay.Input) (logreplay.Page, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.inputs = append(r.inputs, in)
	if r.err != nil {
		return logreplay.Page{}, r.err
	}
	return r.page, nil
}

// stubSearcher answers Search calls. A per-execution canned result, or a
// func to vary the reply by input (task-scoped aggregation tests). Records
// every input it saw.
type stubSearcher struct {
	mu     sync.Mutex
	inputs []logsearch.Input
	result logsearch.Result
	fn     func(logsearch.Input) (logsearch.Result, error)
	err    error
}

func (s *stubSearcher) Search(_ context.Context, in logsearch.Input) (logsearch.Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.inputs = append(s.inputs, in)
	if s.err != nil {
		return logsearch.Result{}, s.err
	}
	if s.fn != nil {
		return s.fn(in)
	}
	return s.result, nil
}
