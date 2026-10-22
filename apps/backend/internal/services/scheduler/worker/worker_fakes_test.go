package worker

import (
	"cmp"
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/memstate"
)

type fakePublisher struct{}

func (fakePublisher) Publish(context.Context, string, any) error { return nil }

// liveRegistry returns a registry with conns live; a conn without an org or
// runner is org1's r1.
func liveRegistry(conns ...domain.RunnerConnection) *memstate.ConnectionRegistry {
	reg := memstate.NewConnectionRegistry(memstate.ConnRegistryDeps{})
	for _, c := range conns {
		c.OrgID = cmp.Or(c.OrgID, "org1")
		c.RunnerID = cmp.Or(c.RunnerID, "r1")
		_ = reg.Register(context.Background(), c)
	}
	return reg
}

type memSchedules struct {
	due      []domain.Schedule
	needInit []domain.Schedule
	saved    map[string]time.Time
}

func (m *memSchedules) ListDueSchedules(_ context.Context, _ time.Time, _ int) ([]domain.Schedule, error) {
	return m.due, nil
}

func (m *memSchedules) ListSchedulesNeedingInit(_ context.Context, _ int) ([]domain.Schedule, error) {
	return m.needInit, nil
}

// AdvanceScheduleNextRunAt emulates the CAS: it compares `from` against the
// staged due/needInit row's NextRunAt and reports 0 rows on mismatch or on a
// repeat advance from the same value.
func (m *memSchedules) AdvanceScheduleNextRunAt(_ context.Context, id string, from *time.Time, next time.Time, _ time.Time) (int64, error) {
	if m.saved == nil {
		m.saved = map[string]time.Time{}
	}
	if cur, ok := m.saved[id]; ok {
		// Row was already advanced this test: CAS succeeds only from there.
		if from == nil || !from.Equal(cur) {
			return 0, nil
		}
	}
	m.saved[id] = next
	return 1, nil
}

type memTasks struct {
	tasks   map[string]domain.Task
	fetches int // GetTaskByID call count, for cache-hit assertions
}

func (m *memTasks) GetRunnerByID(_ context.Context, id string) (domain.Runner, error) {
	return domain.Runner{ID: id, Enabled: true}, nil
}

func (m *memTasks) GetTaskByRunnerName(_ context.Context, runnerID, name string) (domain.Task, error) {
	for _, task := range m.tasks {
		if task.RunnerID == runnerID && task.Name == name {
			return task, nil
		}
	}
	return domain.Task{}, core.ErrNotFound
}

func (m *memTasks) GetTaskByID(_ context.Context, id string) (domain.Task, error) {
	m.fetches++
	t, ok := m.tasks[id]
	if !ok {
		return domain.Task{}, core.ErrNotFound
	}
	return t, nil
}

type memRunners struct {
	runners map[string]domain.Runner
	fetches int // GetRunnerByID call count, for cache-hit assertions
}

func (m *memRunners) GetRunnerByID(_ context.Context, id string) (domain.Runner, error) {
	m.fetches++
	r, ok := m.runners[id]
	if !ok {
		return domain.Runner{}, core.ErrNotFound
	}
	return r, nil
}

type memTriggers struct{}

func (m *memTriggers) ListTaskTriggersBySource(context.Context, string) ([]domain.TaskTrigger, error) {
	return nil, nil
}

type memFactory struct{ bundle OrgRepos }

func (m *memFactory) Open(context.Context, string) (OrgRepos, func(), error) {
	return m.bundle, func() {}, nil
}

// errEarliestExecs makes the wake-candidate read fail, emulating a transient
// DB error mid-cycle.
type errEarliestExecs struct {
	memExecs
}

func (e *errEarliestExecs) WakeCandidates(context.Context) (domain.WakeCandidates, error) {
	return domain.WakeCandidates{}, fmt.Errorf("transient db error")
}

type capturePublisher struct {
	topics   []string
	payloads []any
	err      error
}

func (c *capturePublisher) Publish(_ context.Context, topic string, payload any) error {
	c.topics = append(c.topics, topic)
	c.payloads = append(c.payloads, payload)
	return c.err
}

type recordingArchives struct {
	deletes [][]string
	err     error
}

