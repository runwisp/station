package taskmgmt

import (
	"context"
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
			return k.Name + "\x00" + k.ID
		}
		return fmt.Sprintf("%t\x00%s\x00%s\x00%s", k.Ungrouped, k.Group, k.Name, k.ID)
	}
	var after string
	if f.After != nil {
		after = key(domain.Task{Group: f.After.Group, Name: f.After.Name, ID: f.After.ID})
	}
	out := make([]domain.Task, 0)
	for _, t := range r.s.tasks {
		if t.Trashed() != f.Deleted || (f.RunnerID != "" && t.RunnerID != f.RunnerID) ||
			!f.Scope.Allows(t.ID, t.RunnerID) || (f.After != nil && key(t) <= after) {
			continue
		}
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return key(out[i]) < key(out[j]) })
	if len(out) > f.Limit {
		out = out[:f.Limit]
	}
	return out, nil
}

func (r *fakeRepo) ListUpcoming(context.Context, *domain.TaskScope, int) ([]domain.UpcomingRun, error) {
	return nil, nil
}

func (r *fakeRepo) CountTaskPage(ctx context.Context, f domain.TaskListFilter, limit int) (int, error) {
	f.After, f.Limit = nil, limit
	tasks, err := r.ListTaskPage(ctx, f)
	return len(tasks), err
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

