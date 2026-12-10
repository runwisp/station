package taskmgmt

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/testutil"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
)

// fakeStore is a per-org in-memory backing store mirroring taskmgmt.Repo.
type fakeStore struct {
	mu         sync.Mutex
	tasksHash  string
	runners    map[string]domain.Runner
	tasks      map[string]domain.Task
	schedules  map[string]map[string]domain.Schedule
	triggers   map[string][]domain.TaskTrigger
	executions map[string][]domain.Execution
	rewound    []string // RewindQueuedByRunner runner ids
	logStorage domain.LogStorage
	retention  domain.OrgRetention
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		runners:    map[string]domain.Runner{},
		tasks:      map[string]domain.Task{},
		schedules:  map[string]map[string]domain.Schedule{},
		triggers:   map[string][]domain.TaskTrigger{},
		executions: map[string][]domain.Execution{},
	}
}

type fakeRepo struct{ s *fakeStore }

func (r *fakeRepo) RunInTx(ctx context.Context, fn func(Repo) error) error { return fn(r) }

func (r *fakeRepo) SetRunnerTasksHash(_ context.Context, _, hash string) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	r.s.tasksHash = hash
	return nil
}

func (r *fakeRepo) GetRunnerTasksHash(context.Context, string) (string, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	return r.s.tasksHash, nil
}

func (r *fakeRepo) GetOrgLogStorage(context.Context) (domain.LogStorage, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	return r.s.logStorage, nil
}

func (r *fakeRepo) SetOrgLogStorage(_ context.Context, mode domain.LogStorage) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	r.s.logStorage = mode
	return nil
}

func (r *fakeRepo) GetOrgRetention(context.Context) (domain.OrgRetention, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	return r.s.retention, nil
}

func (r *fakeRepo) SetOrgRetention(_ context.Context, v domain.OrgRetention) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	r.s.retention = v
	return nil
}

func (r *fakeRepo) GetRunnerByID(_ context.Context, id string) (domain.Runner, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	v, ok := r.s.runners[id]
	if !ok {
		return domain.Runner{}, core.ErrNotFound
	}
	return v, nil
}

func (r *fakeRepo) RewindQueuedByRunner(_ context.Context, runnerID string, _ time.Time) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	r.s.rewound = append(r.s.rewound, runnerID)
	return nil
}

func (r *fakeRepo) UpdateRunner(_ context.Context, runner domain.Runner) (domain.Runner, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	if _, ok := r.s.runners[runner.ID]; !ok {
		return domain.Runner{}, core.ErrNotFound
	}
	r.s.runners[runner.ID] = runner
	return runner, nil
}

func (r *fakeRepo) InsertTask(_ context.Context, t domain.Task) (domain.Task, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	r.s.tasks[t.ID] = t
	return t, nil
}

func (r *fakeRepo) UpdateTask(_ context.Context, t domain.Task) (domain.Task, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	if _, ok := r.s.tasks[t.ID]; !ok {
		return domain.Task{}, core.ErrNotFound
	}
	r.s.tasks[t.ID] = t
	return t, nil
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

func (r *fakeRepo) SetServiceDesiredState(_ context.Context, id string, state domain.ServiceDesiredState) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	t, ok := r.s.tasks[id]
	if !ok {
		return core.ErrNotFound
	}
	t.DesiredState = state
	r.s.tasks[id] = t
	return nil
}

func (r *fakeRepo) GetTaskByRunnerName(_ context.Context, runnerID, name string) (domain.Task, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	for _, t := range r.s.tasks {
		if t.RunnerID == runnerID && t.Name == name {
			return t, nil
		}
	}
	return domain.Task{}, core.ErrNotFound
}

func (r *fakeRepo) ListTaskPage(_ context.Context, f domain.TaskListFilter) ([]domain.Task, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	key := func(t domain.Task) string {
		k := t.ListKey()
		if f.Sort == domain.TaskSortName {
			return k.Name
		}
		return fmt.Sprintf("%t\x00%s\x00%s", k.Ungrouped, k.Group, k.Name)
	}
	var after string
	if f.After != nil {
		after = key(domain.Task{Group: f.After.Group, Name: f.After.Name})
	}
	out := make([]domain.Task, 0)
	for _, t := range r.s.tasks {
		if t.Trashed() != f.Deleted || (f.RunnerID != "" && t.RunnerID != f.RunnerID) ||
			!f.Scope.Allows(t.ID, t.RunnerID) || (f.After != nil && key(t) <= after) {
			continue
		}
		out = append(out, t)
	}
	// Every copy of the first f.Limit keys, a key's copies by runner.
	sort.Slice(out, func(i, j int) bool {
		if key(out[i]) != key(out[j]) {
			return key(out[i]) < key(out[j])
		}
		return out[i].RunnerID < out[j].RunnerID
	})
	keys := 0
	for i, t := range out {
		if i == 0 || key(t) != key(out[i-1]) {
			keys++
		}
		if keys > f.Limit {
			return out[:i], nil
		}
	}
	return out, nil
}

func (r *fakeRepo) ListUpcoming(context.Context, *domain.TaskScope, int) ([]domain.UpcomingRun, error) {
	return nil, nil
}

func (r *fakeRepo) CountTaskPage(ctx context.Context, f domain.TaskListFilter, limit int) (int, error) {
	f.After, f.Limit = nil, limit
	tasks, err := r.ListTaskPage(ctx, f)
	n := 0
	for i, t := range tasks {
		if i == 0 || t.ListKey() != tasks[i-1].ListKey() {
			n++
		}
	}
	return n, err
}

func (r *fakeRepo) TaskRefsByID(_ context.Context, ids []string) (map[string]string, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	out := map[string]string{}
	for _, id := range ids {
		if t, ok := r.s.tasks[id]; ok {
			out[id] = t.RunnerID + "/" + t.Name
		}
	}
	return out, nil
}

func (r *fakeRepo) CountTasks(_ context.Context) (int64, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	return int64(len(r.s.tasks)), nil
}

func (r *fakeRepo) ListTasksByName(_ context.Context, name string) ([]domain.Task, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	out := make([]domain.Task, 0)
	for _, t := range r.s.tasks {
		if t.Name == name && !t.Trashed() {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].RunnerID < out[j].RunnerID })
	return out, nil
}

func (r *fakeRepo) ListTasksByRunnerID(_ context.Context, runnerID string) ([]domain.Task, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	out := make([]domain.Task, 0)
	for _, t := range r.s.tasks {
		if t.RunnerID == runnerID {
			out = append(out, t)
		}
	}
	return out, nil
}

// NextRunByTask is unused here; the tasks-list enrichment is covered by the
// handler tests and the repo's SQL test.
func (r *fakeRepo) NextRunByTask(_ context.Context, _ []string) (map[string]domain.TaskNextRun, error) {
	return map[string]domain.TaskNextRun{}, nil
}

func (r *fakeRepo) LatestExecByTask(_ context.Context, _ []string) (map[string]domain.TaskLatestRun, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	out := map[string]domain.TaskLatestRun{}
	for taskID, execs := range r.s.executions {
		var latest *domain.Execution
		for i := range execs {
			if latest == nil || execs[i].ID > latest.ID {
				latest = &execs[i]
			}
		}
		if latest != nil {
			out[taskID] = domain.TaskLatestRun{
				ExecutionID: latest.ID,
				Status:      latest.Status,
				CreatedAt:   latest.CreatedAt,
				StartedAt:   latest.StartedAt,
				FinishedAt:  latest.FinishedAt,
			}
		}
	}
	return out, nil
}

func (r *fakeRepo) DeleteTask(_ context.Context, id string) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	delete(r.s.tasks, id)
	delete(r.s.schedules, id)
	delete(r.s.triggers, id)
	delete(r.s.executions, id)
	return nil
}

func (r *fakeRepo) InsertSchedule(_ context.Context, s domain.Schedule) (domain.Schedule, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	if _, ok := r.s.schedules[s.TaskID]; !ok {
		r.s.schedules[s.TaskID] = map[string]domain.Schedule{}
	}
	r.s.schedules[s.TaskID][s.ID] = s
	return s, nil
}

func (r *fakeRepo) ListSchedulesByTaskID(_ context.Context, taskID string) ([]domain.Schedule, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	out := []domain.Schedule{}
	for _, sc := range r.s.schedules[taskID] {
		out = append(out, sc)
	}
	return out, nil
}

func (r *fakeRepo) UpdateSchedule(_ context.Context, s domain.Schedule) (domain.Schedule, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	r.s.schedules[s.TaskID][s.ID] = s
	return s, nil
}

func (r *fakeRepo) DeleteSchedule(_ context.Context, id string) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	for _, byID := range r.s.schedules {
		delete(byID, id)
	}
	return nil
}

func (r *fakeRepo) InsertTaskTrigger(_ context.Context, tr domain.TaskTrigger) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	r.s.triggers[tr.SourceTaskID] = append(r.s.triggers[tr.SourceTaskID], tr)
	return nil
}

func (r *fakeRepo) ListTaskTriggersBySource(_ context.Context, sourceTaskID string) ([]domain.TaskTrigger, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	return append([]domain.TaskTrigger(nil), r.s.triggers[sourceTaskID]...), nil
}

func (r *fakeRepo) DeleteTaskTriggersBySource(_ context.Context, sourceTaskID string) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	delete(r.s.triggers, sourceTaskID)
	return nil
}

func (r *fakeRepo) CountExecutionsFiltered(_ context.Context, f domain.ExecutionListFilter, limit int) (int, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	return min(len(r.s.executions[f.TaskID]), limit), nil
}

func (r *fakeRepo) ListExecutionsByTaskID(_ context.Context, taskID string, f domain.ExecutionListFilter) ([]domain.Execution, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	return testutil.PageExecutions(r.s.executions[taskID], f), nil
}

func (r *fakeRepo) GetExecutionByID(_ context.Context, id string) (domain.Execution, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	for _, list := range r.s.executions {
		for _, e := range list {
			if e.ID == id {
				return e, nil
			}
		}
	}
	return domain.Execution{}, core.ErrNotFound
}

type fakeRepoFor struct {
	mu     sync.Mutex
	stores map[string]*fakeStore
}

func newFakeRepoFor() *fakeRepoFor { return &fakeRepoFor{stores: map[string]*fakeStore{}} }

func (f *fakeRepoFor) Open(_ context.Context, orgID string) (Repo, func(), error) {
	f.mu.Lock()
	s, ok := f.stores[orgID]
	if !ok {
		s = newFakeStore()
		f.stores[orgID] = s
	}
	f.mu.Unlock()
	return &fakeRepo{s: s}, func() {}, nil
}

// recordingPublisher stores every published event for assertion.
type recordingPublisher struct {
	mu     sync.Mutex
	events []publishedEvent
}

type publishedEvent struct {
	Topic   string
	Payload msg.ScheduleEvent
}

func (p *recordingPublisher) Publish(_ context.Context, topic string, payload any) error {
	ev, ok := payload.(msg.ScheduleEvent)
	if !ok {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.events = append(p.events, publishedEvent{Topic: topic, Payload: ev})
	return nil
}

type recordingArchives struct {
	deletes [][]string
	err     error
}

func (a *recordingArchives) Delete(_ context.Context, _ string, paths []string) error {
	a.deletes = append(a.deletes, paths)
	return a.err
}

func (r *fakeRepo) ListLogPathsByTask(_ context.Context, taskID string) ([]string, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	var out []string
	for _, e := range r.s.executions[taskID] {
		if e.LogPath != nil {
			out = append(out, *e.LogPath)
		}
	}
	return out, nil
}

// createOne creates a task on its one runner and returns that copy.
// testScript is a valid script for tests that don't care which.
var testScript = json.RawMessage(`{"type":"shell","script":"echo hi"}`)

// createOne creates in on its one runner, with testScript when in has none.
func createOne(svc *Service, ctx context.Context, orgID string, in CreateTaskInput) (TaskWithChildren, error) {
	if len(in.Script) == 0 {
		in.Script = testScript
	}
	out, err := svc.CreateTask(ctx, orgID, in)
	if err != nil {
		return TaskWithChildren{}, err
	}
	return out[0], nil
}
