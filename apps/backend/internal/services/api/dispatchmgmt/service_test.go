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
	hours  []domain.ExecutionHour // CountExecutionsByHour's rows
	since  time.Time              // CountExecutionsByHour's last bound
	keys   map[string]string      // ExecutionIDByIdempotencyKey's rows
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
func (f *fakeRepo) ExecutionIDByIdempotencyKey(_ context.Context, _, key string) (string, error) {
	if id, ok := f.keys[key]; ok {
		return id, nil
	}
	return "", core.ErrNotFound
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
func (f *fakeRepo) SummarizeExecutions(context.Context, time.Time, domain.ExecutionSummaryFilter) (domain.ExecutionSummary, error) {
	return domain.ExecutionSummary{}, nil
}
func (f *fakeRepo) CountExecutionsByHour(_ context.Context, since time.Time, _ domain.ExecutionSummaryFilter) ([]domain.ExecutionHour, error) {
	f.since = since
	return f.hours, nil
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

	_, err := svc.Dispatch(context.Background(), DispatchInput{OrgID: "org1", RunnerID: "r1", TaskID: "task1"})
	if !errors.Is(err, ErrTaskOutOfSync) {
		t.Fatalf("Dispatch err = %v, want ErrTaskOutOfSync", err)
	}
	if pub.enqueues != 0 {
		t.Errorf("out_of_sync task published %d enqueue cmds, want 0", pub.enqueues)
	}
}

func TestDispatch_ServiceTaskRejected(t *testing.T) {
	repo := &fakeRepo{
		runner: domain.Runner{ID: "r1", Enabled: true},
		task:   domain.Task{ID: "task1", RunnerID: "r1", Enabled: true, Kind: domain.KindService},
	}
	pub := &countingPublisher{}
	svc := New(Deps{
		Repo:      fakeRepoFor{repo: repo},
		Publisher: pub,
		Clock:     timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)),
	})

	_, err := svc.Dispatch(context.Background(), DispatchInput{OrgID: "org1", RunnerID: "r1", TaskID: "task1"})
	if !errors.Is(err, ErrCannotDispatchService) {
		t.Fatalf("Dispatch err = %v, want ErrCannotDispatchService", err)
	}
	if pub.enqueues != 0 {
		t.Errorf("service task published %d enqueue cmds, want 0", pub.enqueues)
	}
}

// A task whose runwisp.toml turns manual_trigger off is refused here, not by
// its daemon.
func TestDispatch_ManualTriggerOffRejected(t *testing.T) {
	repo := &fakeRepo{
		runner: domain.Runner{ID: "r1", Enabled: true},
		task:   domain.Task{ID: "task1", RunnerID: "r1", Enabled: true, NoManualTrigger: true},
	}
	pub := &countingPublisher{}
	svc := New(Deps{
		Repo:      fakeRepoFor{repo: repo},
		Publisher: pub,
		Clock:     timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)),
	})
	_, err := svc.Dispatch(context.Background(), DispatchInput{OrgID: "org1", RunnerID: "r1", TaskID: "task1"})
	if !errors.Is(err, core.ErrManualTriggerOff) || pub.enqueues != 0 {
		t.Fatalf("Dispatch err = %v, %d enqueued; want ErrManualTriggerOff and none", err, pub.enqueues)
	}
}

// A repeated Idempotency-Key answers with the run it created, not a new one.
func TestDispatch_RepeatedKeyReturnsItsRun(t *testing.T) {
	repo := &fakeRepo{
		runner: domain.Runner{ID: "r1", Enabled: true},
		task:   domain.Task{ID: "task1", RunnerID: "r1", Enabled: true},
		keys:   map[string]string{"used": "e1"},
	}
	pub := &countingPublisher{}
	svc := New(Deps{Repo: fakeRepoFor{repo: repo}, Publisher: pub, Clock: timex.NewFakeAt(time.Unix(0, 0))})
	in := DispatchInput{OrgID: "org1", RunnerID: "r1", TaskID: "task1", IdempotencyKey: "used"}
	if id, err := svc.Dispatch(context.Background(), in); err != nil || id != "e1" || pub.enqueues != 0 {
		t.Fatalf("Dispatch = %q, %v, %d enqueued; want e1 and none", id, err, pub.enqueues)
	}
	in.IdempotencyKey = "fresh"
	if id, err := svc.Dispatch(context.Background(), in); err != nil || id == "e1" || pub.enqueues != 1 {
		t.Fatalf("Dispatch = %q, %v, %d enqueued; want a new run", id, err, pub.enqueues)
	}
}

func TestDispatch_InSyncTaskEnqueues(t *testing.T) {
	repo := &fakeRepo{
		runner: domain.Runner{ID: "r1", Enabled: true},
		task:   domain.Task{ID: "task1", RunnerID: "r1", Enabled: true},
	}
	pub := &countingPublisher{}
	svc := New(Deps{
		Repo:      fakeRepoFor{repo: repo},
		Publisher: pub,
		Clock:     timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)),
	})

	if _, err := svc.Dispatch(context.Background(), DispatchInput{OrgID: "org1", RunnerID: "r1", TaskID: "task1"}); err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	if pub.enqueues != 1 {
		t.Errorf("in-sync task published %d enqueue cmds, want 1", pub.enqueues)
	}
}

func TestDispatch_MergesTaskDefaultsWithOverride(t *testing.T) {
	repo := &fakeRepo{
		runner: domain.Runner{ID: "r1", Enabled: true},
		task: domain.Task{
			ID: "task1", RunnerID: "r1", Enabled: true,
			InputValues:     domain.InputValues{"a": "task-default", "b": "task-default"},
			InputDefinition: domain.InputDefinition{"b": {}},
		},
	}
	pub := &countingPublisher{}
	svc := New(Deps{
		Repo:      fakeRepoFor{repo: repo},
		Publisher: pub,
		Clock:     timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)),
	})

	_, err := svc.Dispatch(context.Background(), DispatchInput{
		OrgID: "org1", RunnerID: "r1", TaskID: "task1",
		InputValues: map[string]string{"b": "override"},
	})
	if err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	want := map[string]string{"a": "task-default", "b": "override"}
	if pub.lastCmd.InputValues["a"] != want["a"] || pub.lastCmd.InputValues["b"] != want["b"] {
		t.Errorf("enqueued InputValues = %v, want %v", pub.lastCmd.InputValues, want)
	}
}

// The daemon turns input values into the process environment, so a caller who
// may only run a task can't add names the task doesn't declare; an undeclared
// key equal to the task's own value (a run page's Rerun) still goes through.
func TestDispatch_UndeclaredInputRejected(t *testing.T) {
	repo := &fakeRepo{
		runner: domain.Runner{ID: "r1", Enabled: true},
		task: domain.Task{
			ID: "task1", RunnerID: "r1", Enabled: true,
			InputValues:     domain.InputValues{"own": "x"},
			InputDefinition: domain.InputDefinition{"declared": {}},
		},
	}
	pub := &countingPublisher{}
	svc := New(Deps{
		Repo:      fakeRepoFor{repo: repo},
		Publisher: pub,
		Clock:     timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)),
	})
	for _, values := range []map[string]string{{"LD_PRELOAD": "/tmp/x.so"}, {"own": "changed"}} {
		_, err := svc.Dispatch(context.Background(), DispatchInput{OrgID: "org1", RunnerID: "r1", TaskID: "task1", InputValues: values})
		if !errors.Is(err, ErrInvalidInputValues) {
			t.Errorf("Dispatch(%v) err = %v, want ErrInvalidInputValues", values, err)
		}
	}
	if _, err := svc.Dispatch(context.Background(), DispatchInput{OrgID: "org1", RunnerID: "r1", TaskID: "task1",
		InputValues: map[string]string{"declared": "y", "own": "x"}}); err != nil {
		t.Errorf("Dispatch(declared + unchanged own) err = %v", err)
	}
	if pub.enqueues != 1 {
		t.Errorf("published %d enqueue cmds, want 1", pub.enqueues)
	}
}

func TestDispatch_MissingRequiredParamRejected(t *testing.T) {
	repo := &fakeRepo{
		runner: domain.Runner{ID: "r1", Enabled: true},
		task: domain.Task{
			ID: "task1", RunnerID: "r1", Enabled: true,
			InputDefinition: domain.InputDefinition{"needed": {Required: true}},
		},
	}
	pub := &countingPublisher{}
	svc := New(Deps{
		Repo:      fakeRepoFor{repo: repo},
		Publisher: pub,
		Clock:     timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)),
	})

	_, err := svc.Dispatch(context.Background(), DispatchInput{OrgID: "org1", RunnerID: "r1", TaskID: "task1"})
	if !errors.Is(err, ErrInvalidInputValues) {
		t.Fatalf("Dispatch err = %v, want ErrInvalidInputValues", err)
	}
	if pub.enqueues != 0 {
		t.Errorf("missing required param published %d enqueue cmds, want 0", pub.enqueues)
	}
}
