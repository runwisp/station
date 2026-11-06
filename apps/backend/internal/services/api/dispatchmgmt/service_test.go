package dispatchmgmt

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

// fakeRepo is a minimal per-org read surface for the Dispatch validation path.
type fakeRepo struct {
	runner domain.Runner
	task   domain.Task
	recent []domain.Execution
	exec   *domain.Execution // GetExecutionByID's row (nil: not found)
	org    domain.LogStorage
}

func (f *fakeRepo) GetOrgLogStorage(context.Context) (domain.LogStorage, error) { return f.org, nil }

func (f *fakeRepo) GetRunnerByID(context.Context, string) (domain.Runner, error) {
	return f.runner, nil
}
func (f *fakeRepo) GetTaskByID(_ context.Context, id string) (domain.Task, error) {
	if f.task.Name != "" && id == f.task.Name {
		return domain.Task{}, core.ErrNotFound
	}
	return f.task, nil
}
func (f *fakeRepo) GetTaskByRunnerName(_ context.Context, runnerID, name string) (domain.Task, error) {
	if runnerID != f.task.RunnerID || name != f.task.Name {
		return domain.Task{}, core.ErrNotFound
	}
	return f.task, nil
}
func (f *fakeRepo) GetExecutionByID(context.Context, string) (domain.Execution, error) {
	if f.exec == nil {
		return domain.Execution{}, core.ErrNotFound
	}
	return *f.exec, nil
}
func (f *fakeRepo) ListExecutionEventsByExecution(context.Context, string) ([]domain.ExecutionEvent, error) {
	return nil, nil
}
func (f *fakeRepo) ListExecutions(_ context.Context, fl domain.ExecutionListFilter) ([]domain.Execution, error) {
	if fl.Limit < len(f.recent) {
		return f.recent[:fl.Limit], nil
	}
	return f.recent, nil
}
func (f *fakeRepo) CountExecutionsFiltered(_ context.Context, _ domain.ExecutionListFilter, limit int) (int, error) {
	return min(len(f.recent), limit), nil
}
func (f *fakeRepo) SummarizeExecutions(context.Context, time.Time) (domain.ExecutionSummary, error) {
	return domain.ExecutionSummary{}, nil
}
func (f *fakeRepo) ListExecutionsByTaskID(context.Context, string, domain.ExecutionListFilter) ([]domain.Execution, error) {
	return nil, nil
}
func (f *fakeRepo) SoftDeleteExecution(context.Context, string, time.Time) (bool, error) {
	return false, nil
}
func (f *fakeRepo) RestoreExecution(context.Context, string, time.Time) (bool, error) {
	return false, nil
}

func (f *fakeRepo) SetExecutionStoppedBy(context.Context, string, string) (bool, error) {
	return false, nil
}
func (f *fakeRepo) StreamServiceExecutionLog(_ context.Context, _, prefix string) (bool, error) {
	if f.exec == nil || f.exec.ServiceInstance == nil || f.exec.Status.IsTerminal() ||
		(f.exec.LogPath != nil && *f.exec.LogPath != prefix) {
		return false, nil
	}
	f.exec.LogPath = &prefix
	return true, nil
}

type fakeRepoFor struct{ repo *fakeRepo }

func (f fakeRepoFor) Open(context.Context, string) (Repo, func(), error) {
	return f.repo, func() {}, nil
}

// countingPublisher records enqueue publishes so a test can assert the doomed
// dispatch never reached the work queue, and captures the last cmd's InputValues
// so a test can assert the task-defaults merge.
type countingPublisher struct {
	enqueues int
	lastCmd  msg.ExecutionEnqueueCmd
	reports  int
}

func (p *countingPublisher) PublishEnqueueCmd(_ context.Context, _ string, cmd msg.ExecutionEnqueueCmd) error {
	p.enqueues++
	p.lastCmd = cmd
	return nil
}
func (p *countingPublisher) PublishReport(context.Context, string, msg.ExecutionUpdateEvent) error {
	p.reports++
	return nil
}

// A finished run is left alone, except one the station ended on a disconnect:
// its runner may still be running it, so the stop intent still goes out.
func TestStop_TerminalOnlyWhenNotLostToDisconnect(t *testing.T) {
	lost, timedOut := domain.EndReasonConnectionLost, domain.EndReason("timeout")
	for name, tc := range map[string]struct {
		exec domain.Execution
		want StopOutcome
	}{
		"connection lost": {domain.Execution{ID: "e1", RunnerID: "r1", Status: domain.ExecutionStatusCrashed, EndReason: &lost}, StopOutcomeStopped},
		"other crash":     {domain.Execution{ID: "e1", RunnerID: "r1", Status: domain.ExecutionStatusCrashed, EndReason: &timedOut}, StopOutcomeNoOp},
		"succeeded":       {domain.Execution{ID: "e1", RunnerID: "r1", Status: domain.ExecutionStatusOK}, StopOutcomeNoOp},
	} {
		t.Run(name, func(t *testing.T) {
			exec := tc.exec
			pub := &countingPublisher{}
			svc := New(Deps{
				Repo:      fakeRepoFor{repo: &fakeRepo{runner: domain.Runner{ID: "r1", Enabled: true}, exec: &exec}},
				Publisher: pub,
				Clock:     timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)),
			})
			got, err := svc.Stop(context.Background(), StopInput{OrgID: "org1", RunnerID: "r1", ExecutionID: "e1"})
			if err != nil || got != tc.want {
				t.Fatalf("Stop = %v, %v; want %v", got, err, tc.want)
			}
			if want := map[bool]int{true: 1, false: 0}[tc.want == StopOutcomeStopped]; pub.reports != want {
				t.Errorf("stop intents = %d, want %d", pub.reports, want)
			}
		})
	}
}

// Disabling a task stops its cron and trigger starts only: Run now still works.
func TestDispatch_DisabledTaskStillRuns(t *testing.T) {
	repo := &fakeRepo{
		runner: domain.Runner{ID: "r1", Enabled: true},
		task:   domain.Task{ID: "task1", RunnerID: "r1"},
	}
	pub := &countingPublisher{}
	svc := New(Deps{
		Repo:      fakeRepoFor{repo: repo},
		Publisher: pub,
		Clock:     timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)),
	})

	_, err := svc.Dispatch(context.Background(), DispatchInput{OrgID: "org1", RunnerID: "r1", TaskID: "task1"})
	if err != nil || pub.enqueues != 1 {
		t.Fatalf("Dispatch err = %v enqueues = %d, want one enqueue", err, pub.enqueues)
	}
}

func TestDispatch_DisabledRunnerRejected(t *testing.T) {
	repo := &fakeRepo{
		runner: domain.Runner{ID: "r1"},
		task:   domain.Task{ID: "task1", RunnerID: "r1", Enabled: true},
	}
	pub := &countingPublisher{}
	svc := New(Deps{
		Repo:      fakeRepoFor{repo: repo},
		Publisher: pub,
		Clock:     timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)),
	})

	_, err := svc.Dispatch(context.Background(), DispatchInput{OrgID: "org1", RunnerID: "r1", TaskID: "task1"})
	if !errors.Is(err, ErrRunnerDisabled) || pub.enqueues != 0 {
		t.Fatalf("Dispatch err = %v enqueues = %d, want ErrRunnerDisabled and none", err, pub.enqueues)
	}
}

func TestDispatch_OutOfSyncTaskRejected(t *testing.T) {
	repo := &fakeRepo{
		runner: domain.Runner{ID: "r1", Enabled: true},
		task:   domain.Task{ID: "task1", RunnerID: "r1", Enabled: true, DeletedAt: &time.Time{}},
	}
	pub := &countingPublisher{}
	svc := New(Deps{
		Repo:      fakeRepoFor{repo: repo},
		Publisher: pub,
		Clock:     timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)),
	})

