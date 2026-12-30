package orgfake

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/testutil"
)

// TaskRepo is taskmgmt.Repo over one org's rows, less RunInTx. A test touching
// a field directly holds the lock.
type TaskRepo struct {
	sync.Mutex
	TasksHash  string
	Runners    map[string]domain.Runner
	Tasks      map[string]domain.Task
	Schedules  map[string]map[string]domain.Schedule // by task, then schedule
	Triggers   map[string][]domain.TaskTrigger       // by source task
	Executions map[string][]domain.Execution         // by task
	Changes    map[string][]domain.TaskChange        // by task, oldest first
	Rewound    []string                              // RewindQueuedByRunner runner ids
	// MissedRestarts is the last service SetServiceDesiredState restarted.
	MissedRestarts []string
	LogStorage     domain.LogStorage
	Retention      domain.OrgRetention
}

// NewTaskRepo returns an empty TaskRepo.
func NewTaskRepo() *TaskRepo {
	return &TaskRepo{
		Runners:    map[string]domain.Runner{},
		Tasks:      map[string]domain.Task{},
		Schedules:  map[string]map[string]domain.Schedule{},
		Triggers:   map[string][]domain.TaskTrigger{},
		Executions: map[string][]domain.Execution{},
		Changes:    map[string][]domain.TaskChange{},
	}
}

func (r *TaskRepo) SetRunnerTasksHash(_ context.Context, _, hash string) error {
	r.Lock()
	defer r.Unlock()
	r.TasksHash = hash
	return nil
}

func (r *TaskRepo) GetRunnerTasksHash(context.Context, string) (string, error) {
	r.Lock()
	defer r.Unlock()
	return r.TasksHash, nil
}

func (r *TaskRepo) GetOrgLogStorage(context.Context) (domain.LogStorage, error) {
	r.Lock()
	defer r.Unlock()
	return r.LogStorage, nil
}

func (r *TaskRepo) SetOrgLogStorage(_ context.Context, mode domain.LogStorage) error {
	r.Lock()
	defer r.Unlock()
	r.LogStorage = mode
	return nil
}

func (r *TaskRepo) GetOrgRetention(context.Context) (domain.OrgRetention, error) {
	r.Lock()
	defer r.Unlock()
	return r.Retention, nil
}

func (r *TaskRepo) SetOrgRetention(_ context.Context, v domain.OrgRetention) error {
	r.Lock()
	defer r.Unlock()
	r.Retention = v
	return nil
}

func (r *TaskRepo) GetRunnerByID(_ context.Context, id string) (domain.Runner, error) {
	r.Lock()
	defer r.Unlock()
	v, ok := r.Runners[id]
	if !ok {
		return domain.Runner{}, core.ErrNotFound
	}
	return v, nil
}

func (r *TaskRepo) RewindQueuedByRunner(_ context.Context, runnerID string, _ time.Time) error {
	r.Lock()
	defer r.Unlock()
	r.Rewound = append(r.Rewound, runnerID)
	return nil
}

func (r *TaskRepo) UpdateRunner(_ context.Context, runner domain.Runner) (domain.Runner, error) {
	r.Lock()
	defer r.Unlock()
	if _, ok := r.Runners[runner.ID]; !ok {
		return domain.Runner{}, core.ErrNotFound
	}
	r.Runners[runner.ID] = runner
	return runner, nil
}

func (r *TaskRepo) InsertTask(_ context.Context, t domain.Task) (domain.Task, error) {
	r.Lock()
	defer r.Unlock()
	r.Tasks[t.ID] = t
	return t, nil
}

func (r *TaskRepo) UpdateTask(_ context.Context, t domain.Task) (domain.Task, error) {
	r.Lock()
	defer r.Unlock()
	if _, ok := r.Tasks[t.ID]; !ok {
		return domain.Task{}, core.ErrNotFound
	}
	r.Tasks[t.ID] = t
	return t, nil
}

func (r *TaskRepo) GetTaskByID(_ context.Context, id string) (domain.Task, error) {
	r.Lock()
	defer r.Unlock()
	v, ok := r.Tasks[id]
	if !ok {
		return domain.Task{}, core.ErrNotFound
	}
	return v, nil
}

func (r *TaskRepo) SetServiceDesiredState(_ context.Context, id string, state domain.ServiceDesiredState, restartAt *time.Time) error {
	r.Lock()
	defer r.Unlock()
	t, ok := r.Tasks[id]
	if !ok {
		return core.ErrNotFound
	}
	t.DesiredState = state
	r.Tasks[id] = t
	r.MissedRestarts = nil
	if restartAt != nil {
		r.MissedRestarts = []string{id}
	}
	return nil
}

// MissedServiceRestarts returns MissedRestarts: the last restart asked for,
// as if every connecting daemon had been away for it.
func (r *TaskRepo) MissedServiceRestarts(context.Context, string) ([]string, error) {
	r.Lock()
	defer r.Unlock()
	return r.MissedRestarts, nil
}

func (r *TaskRepo) GetTaskByRunnerName(_ context.Context, runnerID, name string) (domain.Task, error) {
	r.Lock()
	defer r.Unlock()
	for _, t := range r.Tasks {
		if t.RunnerID == runnerID && t.Name == name {
			return t, nil
		}
	}
	return domain.Task{}, core.ErrNotFound
}

func (r *TaskRepo) ListTaskPage(_ context.Context, f domain.TaskListFilter) ([]domain.Task, error) {
	r.Lock()
	defer r.Unlock()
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
	for _, t := range r.Tasks {
		if t.Trashed() != f.Deleted || (f.RunnerID != "" && t.RunnerID != f.RunnerID) ||
			(f.Kind != "" && t.Kind.IsService() != f.Kind.IsService()) || !f.Scope.Allows(t.ID, t.RunnerID) || (f.After != nil && key(t) <= after) {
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

func (r *TaskRepo) ListUpcoming(context.Context, *domain.TaskScope, int) ([]domain.UpcomingRun, error) {
	return nil, nil
}

func (r *TaskRepo) CountTaskPage(ctx context.Context, f domain.TaskListFilter, limit int) (int, error) {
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

func (r *TaskRepo) TaskRefsByID(_ context.Context, ids []string) (map[string]string, error) {
	r.Lock()
	defer r.Unlock()
	out := map[string]string{}
	for _, id := range ids {
		if t, ok := r.Tasks[id]; ok {
			out[id] = t.RunnerID + "/" + t.Name
		}
	}
	return out, nil
}

func (r *TaskRepo) CountTasks(_ context.Context) (int64, error) {
	r.Lock()
	defer r.Unlock()
	return int64(len(r.Tasks)), nil
}

func (r *TaskRepo) ListTasksByName(_ context.Context, name string) ([]domain.Task, error) {
	r.Lock()
	defer r.Unlock()
	out := make([]domain.Task, 0)
	for _, t := range r.Tasks {
		if t.Name == name && !t.Trashed() {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].RunnerID < out[j].RunnerID })
	return out, nil
}

func (r *TaskRepo) ListTasksByRunnerID(_ context.Context, runnerID string) ([]domain.Task, error) {
	r.Lock()
	defer r.Unlock()
	out := make([]domain.Task, 0)
	for _, t := range r.Tasks {
		if t.RunnerID == runnerID {
			out = append(out, t)
		}
	}
	return out, nil
}

func (r *TaskRepo) NextRunByTask(_ context.Context, _ []string) (map[string]domain.TaskNextRun, error) {
	r.Lock()
	defer r.Unlock()
	out := map[string]domain.TaskNextRun{}
	for taskID, scheds := range r.Schedules {
		for _, sc := range scheds {
			if !sc.Enabled || sc.NextRunAt == nil {
				continue
			}
			if cur, ok := out[taskID]; !ok || sc.NextRunAt.Before(cur.At) {
				out[taskID] = domain.TaskNextRun{At: *sc.NextRunAt, Cron: sc.Cron}
			}
		}
	}
	return out, nil
}

func (r *TaskRepo) LatestExecByTask(_ context.Context, _ []string) (map[string]domain.TaskLatestRun, error) {
	r.Lock()
	defer r.Unlock()
	out := map[string]domain.TaskLatestRun{}
	for taskID, execs := range r.Executions {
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

func (r *TaskRepo) DeleteTask(_ context.Context, id string) error {
	r.Lock()
	defer r.Unlock()
	delete(r.Tasks, id)
	delete(r.Changes, id)
	delete(r.Schedules, id)
	delete(r.Triggers, id)
	delete(r.Executions, id)
	return nil
}

func (r *TaskRepo) InsertSchedule(_ context.Context, s domain.Schedule) (domain.Schedule, error) {
	r.Lock()
	defer r.Unlock()
	if _, ok := r.Schedules[s.TaskID]; !ok {
		r.Schedules[s.TaskID] = map[string]domain.Schedule{}
	}
	r.Schedules[s.TaskID][s.ID] = s
	return s, nil
}

func (r *TaskRepo) ListSchedulesByTaskID(_ context.Context, taskID string) ([]domain.Schedule, error) {
	r.Lock()
	defer r.Unlock()
	out := []domain.Schedule{}
	for _, sc := range r.Schedules[taskID] {
		out = append(out, sc)
	}
	return out, nil
}

func (r *TaskRepo) UpdateSchedule(_ context.Context, s domain.Schedule) (domain.Schedule, error) {
	r.Lock()
	defer r.Unlock()
	r.Schedules[s.TaskID][s.ID] = s
	return s, nil
}

func (r *TaskRepo) DeleteSchedule(_ context.Context, id string) error {
	r.Lock()
	defer r.Unlock()
	for _, byID := range r.Schedules {
		delete(byID, id)
	}
	return nil
}

func (r *TaskRepo) InsertTaskTrigger(_ context.Context, tr domain.TaskTrigger) error {
	r.Lock()
	defer r.Unlock()
	r.Triggers[tr.SourceTaskID] = append(r.Triggers[tr.SourceTaskID], tr)
	return nil
}

func (r *TaskRepo) ListTaskTriggersBySource(_ context.Context, sourceTaskID string) ([]domain.TaskTrigger, error) {
	r.Lock()
	defer r.Unlock()
	return append([]domain.TaskTrigger(nil), r.Triggers[sourceTaskID]...), nil
}

func (r *TaskRepo) DeleteTaskTriggersBySource(_ context.Context, sourceTaskID string) error {
	r.Lock()
	defer r.Unlock()
	delete(r.Triggers, sourceTaskID)
	return nil
}

func (r *TaskRepo) CountExecutionsFiltered(_ context.Context, f domain.ExecutionListFilter, limit int) (int, error) {
	r.Lock()
	defer r.Unlock()
	return min(len(r.Executions[f.TaskID]), limit), nil
}

func (r *TaskRepo) ListExecutionsByTaskID(_ context.Context, taskID string, f domain.ExecutionListFilter) ([]domain.Execution, error) {
	r.Lock()
	defer r.Unlock()
	return testutil.PageExecutions(r.Executions[taskID], f), nil
}

func (r *TaskRepo) GetExecutionByID(_ context.Context, id string) (domain.Execution, error) {
	r.Lock()
	defer r.Unlock()
	for _, list := range r.Executions {
		for _, e := range list {
			if e.ID == id {
				return e, nil
			}
		}
	}
	return domain.Execution{}, core.ErrNotFound
}

func (r *TaskRepo) ListLogPathsByTask(_ context.Context, taskID string) ([]string, error) {
	r.Lock()
	defer r.Unlock()
	var out []string
	for _, e := range r.Executions[taskID] {
		if e.LogPath != nil {
			out = append(out, *e.LogPath)
		}
	}
	return out, nil
}

func (r *TaskRepo) InsertTaskChange(_ context.Context, c domain.TaskChange, keep int) error {
	r.Lock()
	defer r.Unlock()
	list := append(r.Changes[c.TaskID], c)
	r.Changes[c.TaskID] = list[max(0, len(list)-keep):]
	return nil
}

func (r *TaskRepo) ListTaskChanges(_ context.Context, taskIDs []string, limit int) ([]domain.TaskChange, error) {
	r.Lock()
	defer r.Unlock()
	var out []domain.TaskChange
	for _, id := range taskIDs {
		for _, c := range r.Changes[id] {
			c.Before, c.After = nil, nil
			out = append(out, c)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID > out[j].ID })
	seen := map[string]bool{}
	for i, c := range out {
		if seen[c.ID] = true; len(seen) > limit {
			return out[:i], nil
		}
	}
	return out, nil
}

func (r *TaskRepo) GetTaskChange(_ context.Context, taskID, id string) (domain.TaskChange, error) {
	r.Lock()
	defer r.Unlock()
	for _, c := range r.Changes[taskID] {
		if c.ID == id {
			return c, nil
		}
	}
	return domain.TaskChange{}, core.ErrNotFound
}

func (r *TaskRepo) RewriteTaskChanges(_ context.Context, taskID string, rewrite func(json.RawMessage) (json.RawMessage, bool)) error {
	r.Lock()
	defer r.Unlock()
	for i, c := range r.Changes[taskID] {
		c.Before, _ = rewrite(c.Before)
		c.After, _ = rewrite(c.After)
		r.Changes[taskID][i] = c
	}
	return nil
}
