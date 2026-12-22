package worker

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/cron"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/services/scheduler/dispatch"
	"github.com/runwisp/station-backend/internal/testutil"
	"github.com/runwisp/station-backend/internal/testutil/pubrec"
)

type fakePublisher struct{}

func (fakePublisher) Publish(context.Context, string, any) error { return nil }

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

// testBundle returns the repos of an org with tasks, each on an enabled runner.
func testBundle(scheds *memSchedules, execs *memExecs, tasks ...domain.Task) OrgRepos {
	ts, rs := map[string]domain.Task{}, map[string]domain.Runner{}
	for _, t := range tasks {
		ts[t.ID] = t
		rs[t.RunnerID] = domain.Runner{ID: t.RunnerID, Enabled: true}
	}
	return OrgRepos{
		Schedules:  scheds,
		Tasks:      &memTasks{tasks: ts},
		Runners:    &memRunners{runners: rs},
		Executions: execs,
		Triggers:   &memTriggers{},
		Inserter:   &memInserter{execs: execs},
	}
}

// newTestWorker returns a worker for an org with bundle and no live runner,
// unless edit says otherwise.
func newTestWorker(clk timex.Clock, bundle OrgRepos, edit ...func(*Deps)) *Worker {
	d := Deps{
		Wake:        memstate.NewWakeIndex(),
		Concurrency: memstate.NewConcurrencyChecker(nil),
		Publisher:   &pubrec.Publisher{},
		Repos:       &memFactory{bundle: bundle},
		Dispatcher:  testDispatcher(clk, memstate.NewConcurrencyChecker(nil)),
		Cron:        cron.NewEvaluator(),
		Clock:       clk,
	}
	for _, e := range edit {
		e(&d)
	}
	return New(d)
}

// live makes conns the live runner connections a test worker dispatches to.
func live(conns ...domain.RunnerConnection) func(*Deps) {
	return func(d *Deps) { d.Dispatcher = testDispatcher(d.Clock, memstate.NewConcurrencyChecker(nil), conns...) }
}

func testDispatcher(clk timex.Clock, conc *memstate.ConcurrencyChecker, conns ...domain.RunnerConnection) *dispatch.Dispatcher {
	return dispatch.New(dispatch.Deps{
		Registry:    testutil.LiveRegistry(conns...),
		Concurrency: conc,
		Publisher:   &pubrec.Publisher{},
		Clock:       clk,
	})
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

// waitOpened reports whether f opened at least n org DBs within 5s.
func waitOpened(f *perOrgFactory, n int) bool {
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		f.mu.Lock()
		got := len(f.opened)
		f.mu.Unlock()
		if got >= n {
			return true
		}
		time.Sleep(time.Millisecond)
	}
	return false
}

// perOrgFactory hands each goroutine its OWN bundle so the fakes carry no
// shared mutable state across the concurrent processOrg calls: the
// production orgrepos.Factory.Open has the same property (a fresh *sql.DB +
// repo per org). It records the opened ids under a mutex.
type perOrgFactory struct {
	mu     sync.Mutex
	opened []string
}

func (f *perOrgFactory) Open(_ context.Context, orgID string) (OrgRepos, func(), error) {
	f.mu.Lock()
	f.opened = append(f.opened, orgID)
	f.mu.Unlock()
	execs := &memExecs{rows: map[string]domain.Execution{}}
	return OrgRepos{
		Schedules:  &memSchedules{},
		Tasks:      &memTasks{},
		Runners:    &memRunners{},
		Executions: execs,
		Triggers:   &memTriggers{},
		Inserter:   &memInserter{execs: execs},
	}, func() {}, nil
}

func (*memTasks) ListExpiredTrashedTasks(context.Context, int64, int) ([]string, []string, error) {
	return nil, nil, nil
}

func (*memTasks) HardDeleteTrashedTasks(context.Context, []string, int64) error { return nil }
