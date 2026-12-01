package terminalize

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/metrics"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/services/scheduler/triggers"
)

// fakeRepo mimics the guarded terminal UPDATE: rows + err are configurable so
// a test can stage a win (rows=1), a lost race (rows=0), or a DB error.
type fakeRepo struct {
	rows   int64
	err    error
	events []domain.ExecutionEvent
	// rewound records RewindQueuedByRunner's runner ids.
	rewound []string
}

func (r *fakeRepo) RewindQueuedByRunner(_ context.Context, runnerID string, _ time.Time) error {
	r.rewound = append(r.rewound, runnerID)
	return nil
}

func (r *fakeRepo) MarkExecutionTerminalIfActive(_ context.Context, _ string, _ domain.ExecutionStatus, _ *time.Time, _ *int, _ *domain.EndReason, _ *string, _ *int64, _ domain.TerminalReport, _ time.Time) (int64, error) {
	return r.rows, r.err
}

func (r *fakeRepo) InsertExecutionEvent(_ context.Context, ev domain.ExecutionEvent) error {
	r.events = append(r.events, ev)
	return nil
}

// slotHeld returns a checker holding one slot of org1's runner r1 and task t1.
func slotHeld() *memstate.ConcurrencyChecker {
	c := memstate.NewConcurrencyChecker(nil)
	_, _ = c.TryClaim(context.Background(), "org1", "r1", "t1", 0, 0)
	return c
}

// released reports whether that slot was given back.
func released(c *memstate.ConcurrencyChecker) bool {
	runner, task := c.Held("org1", "r1", "t1")
	return runner == 0 && task == 0
}

type fakePublisher struct{ published int }

func (f *fakePublisher) Publish(context.Context, string, any) error {
	f.published++
	return nil
}

func newTerminalizer(conc *memstate.ConcurrencyChecker, pub *fakePublisher, reg *metrics.Registry) *Terminalizer {
	return New(Deps{
		Concurrency: conc,
		Publisher:   pub,
		Clock:       timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)),
		Metrics:     reg,
	})
}

// TestApply_WinRunsAllSideEffects pins the winning branch: rows==1 releases
// the held slot, appends the timeline event, increments the per-reason metric,
// publishes the synthesized update, and reports the win.
func TestApply_WinRunsAllSideEffects(t *testing.T) {
	repo := &fakeRepo{rows: 1}
	conc := slotHeld()
	pub := &fakePublisher{}
	reg := metrics.New(metrics.ServiceStation)
	term := newTerminalizer(conc, pub, reg)

	exec := domain.Execution{ID: "e1", TaskID: "t1", RunnerID: "r1", Status: domain.ExecutionStatusRunning}
	won, err := term.Apply(context.Background(), repo, "org1", exec, Terminal{
		Status:    domain.ExecutionStatusErr,
		EndReason: domain.EndReasonTimeout,
		Publish:   true,
	})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if !won {
		t.Fatal("won=false, want true")
	}
	if !released(conc) {
		t.Error("slot kept, want it released (running holds a slot)")
	}
	if len(repo.rewound) != 1 || repo.rewound[0] != "r1" {
		t.Errorf("rewound=%v want [r1] (freed slot hands off to queued rows)", repo.rewound)
	}
	if len(repo.events) != 1 || repo.events[0].Kind != domain.ExecutionEventTerminal {
		t.Errorf("events=%v want one terminal event", repo.events)
	}
	if pub.published != 1 {
		t.Errorf("published=%d want 1", pub.published)
	}
	if got := testutil.ToFloat64(reg.ExecutionsTerminal.WithLabelValues(string(domain.EndReasonTimeout))); got != 1 {
		t.Errorf("metric=%v want 1", got)
	}
}

// TestApply_LostRaceNoSideEffects pins the load-bearing guard: rows==0 means a
// concurrent writer already won, so this caller must touch nothing.
func TestApply_LostRaceNoSideEffects(t *testing.T) {
	repo := &fakeRepo{rows: 0}
	conc := slotHeld()
	pub := &fakePublisher{}
	reg := metrics.New(metrics.ServiceStation)
	term := newTerminalizer(conc, pub, reg)

	exec := domain.Execution{ID: "e1", TaskID: "t1", RunnerID: "r1", Status: domain.ExecutionStatusRunning}
	won, err := term.Apply(context.Background(), repo, "org1", exec, Terminal{
		Status: domain.ExecutionStatusOK, Publish: true,
	})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if won {
		t.Error("won=true, want false on a lost race")
	}
	if released(conc) || len(repo.events) != 0 || pub.published != 0 || len(repo.rewound) != 0 {
		t.Errorf("lost race ran side effects: released=%v events=%d published=%d rewound=%v",
			released(conc), len(repo.events), pub.published, repo.rewound)
	}
	if got := testutil.ToFloat64(reg.ExecutionsTerminal.WithLabelValues(string(domain.EndReasonTimeout))); got != 0 {
		t.Errorf("metric incremented on a lost race: %v", got)
	}
}

// TestApply_UpdateErrorPropagates: a failing UPDATE returns the error and runs
// no side effects.
func TestApply_UpdateErrorPropagates(t *testing.T) {
	wantErr := errors.New("db down")
	repo := &fakeRepo{err: wantErr}
	conc := slotHeld()
	pub := &fakePublisher{}
	term := newTerminalizer(conc, pub, nil)

	won, err := term.Apply(context.Background(), repo, "org1",
		domain.Execution{ID: "e1", TaskID: "t1", RunnerID: "r1", Status: domain.ExecutionStatusRunning},
		Terminal{Status: domain.ExecutionStatusErr, Publish: true})
	if !errors.Is(err, wantErr) {
		t.Errorf("err=%v want %v", err, wantErr)
	}
	if won {
		t.Error("won=true on error")
	}
	if released(conc) || len(repo.events) != 0 || pub.published != 0 {
		t.Errorf("error path ran side effects: released=%v events=%d published=%d",
			released(conc), len(repo.events), pub.published)
	}
}

// TestApply_NonSlotStatusSkipsRelease: a pending row never claimed a slot, so a
// win must not release one.
func TestApply_NonSlotStatusSkipsRelease(t *testing.T) {
	conc := slotHeld()
	repo := &fakeRepo{rows: 1}
	term := newTerminalizer(conc, &fakePublisher{}, nil)
	won, err := term.Apply(context.Background(), repo, "org1",
		domain.Execution{ID: "e1", TaskID: "t1", RunnerID: "r1", Status: domain.ExecutionStatusPending},
		Terminal{Status: domain.ExecutionStatusSkip})
	if err != nil || !won {
		t.Fatalf("Apply: won=%v err=%v", won, err)
	}
	if released(conc) {
		t.Error("slot released, want it kept (pending holds no slot)")
	}
	if len(repo.rewound) != 0 {
		t.Errorf("rewound=%v want none (no slot freed)", repo.rewound)
	}
}

// TestApply_ServiceRunSkipsRelease: a service run never claimed a slot (its
// daemon started it), so its end must not free a task run's slot.
func TestApply_ServiceRunSkipsRelease(t *testing.T) {
	conc := slotHeld()
	repo := &fakeRepo{rows: 1}
	term := newTerminalizer(conc, &fakePublisher{}, nil)
	won, err := term.Apply(context.Background(), repo, "org1",
		domain.Execution{ID: "e1", TaskID: "t1", RunnerID: "r1", Status: domain.ExecutionStatusRunning, TriggeredBy: domain.TriggerCodeService},
		Terminal{Status: domain.ExecutionStatusErr})
	if err != nil || !won {
		t.Fatalf("Apply: won=%v err=%v", won, err)
	}
	if released(conc) || len(repo.rewound) != 0 {
		t.Errorf("released=%v rewound=%v, want none for a service run", released(conc), repo.rewound)
	}
}

// TestApply_PublishFalseSkipsPublish: writers reacting to an update already on
// the bus leave Publish false so no synthesized event is re-emitted.
func TestApply_PublishFalseSkipsPublish(t *testing.T) {
	pub := &fakePublisher{}
	term := newTerminalizer(memstate.NewConcurrencyChecker(nil), pub, nil)
	won, err := term.Apply(context.Background(), &fakeRepo{rows: 1}, "org1",
		domain.Execution{ID: "e1", Status: domain.ExecutionStatusRunning},
		Terminal{Status: domain.ExecutionStatusOK, Publish: false})
	if err != nil || !won {
		t.Fatalf("Apply: won=%v err=%v", won, err)
	}
	if pub.published != 0 {
		t.Errorf("published=%d want 0 when Publish=false", pub.published)
	}
}

// TestApply_NoEndReasonMetricUnknown: an empty EndReason lands under the
// "unknown" metric label.
func TestApply_NoEndReasonMetricUnknown(t *testing.T) {
	reg := metrics.New(metrics.ServiceStation)
	term := newTerminalizer(memstate.NewConcurrencyChecker(nil), &fakePublisher{}, reg)
	if _, err := term.Apply(context.Background(), &fakeRepo{rows: 1}, "org1",
		domain.Execution{ID: "e1", Status: domain.ExecutionStatusRunning},
		Terminal{Status: domain.ExecutionStatusStopped}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if got := testutil.ToFloat64(reg.ExecutionsTerminal.WithLabelValues("unknown")); got != 1 {
		t.Errorf("unknown metric=%v want 1", got)
	}
}

// chainRepo backs RunPostEffects with in-memory executions, one task, and
// that task's trigger rows; Insert records each new row and makes it
// resolvable for the next chain walk.
type chainRepo struct {
	execs    map[string]domain.Execution
	task     domain.Task
	triggers []domain.TaskTrigger
	inserted []domain.Execution
}

func (r *chainRepo) GetExecutionByID(_ context.Context, id string) (domain.Execution, error) {
	if e, ok := r.execs[id]; ok {
		return e, nil
	}
	return domain.Execution{}, core.ErrNotFound
}

func (r *chainRepo) GetRunnerByID(_ context.Context, id string) (domain.Runner, error) {
	return domain.Runner{ID: id, Enabled: true}, nil
}

func (r *chainRepo) GetTaskByID(context.Context, string) (domain.Task, error) { return r.task, nil }

func (r *chainRepo) ListTaskTriggersBySource(context.Context, string) ([]domain.TaskTrigger, error) {
	return r.triggers, nil
}

func (r *chainRepo) Insert(_ context.Context, e domain.Execution, _ domain.Task) (domain.Execution, error) {
	r.inserted = append(r.inserted, e)
	r.execs[e.ID] = e
	return e, nil
}

func (r *chainRepo) InsertCapped(ctx context.Context, e domain.Execution, task domain.Task) (domain.Execution, bool, error) {
	row, err := r.Insert(ctx, e, task)
	return row, err == nil, err
}

// A retry replays its parent: the parent's inputs, script and priority rather
// than the task's current ones, who or which schedule started it, and the
// parent's trigger-chain position, so a task
// that triggers itself on failure stops at MaxChainHops even across retries.
func TestRunPostEffects_RetryInheritsParentRunAndChain(t *testing.T) {
	maxRetries := 1
	repo := &chainRepo{
		execs: map[string]domain.Execution{},
		task: domain.Task{
			ID: "t1", RunnerID: "r1", Enabled: true, RestartPolicy: domain.RestartOnFailure, MaxRetries: &maxRetries,
			Script: []byte(`"task-now"`), InputValues: domain.InputValues{"env": "task-default"},
		},
		triggers: []domain.TaskTrigger{{SourceTaskID: "t1", TargetTaskID: "t1", Condition: domain.TaskTriggerOnFailure}},
	}
	// e0..e(MaxChainHops) are linked through TriggeredByExecutionID, so the
	// last one sits at the hop limit.
	for i := 0; i <= triggers.MaxChainHops; i++ {
		e := domain.Execution{ID: fmt.Sprintf("e%d", i), TaskID: "t1"}
		if i > 0 {
			prev := fmt.Sprintf("e%d", i-1)
			e.TriggeredByExecutionID = &prev
		}
		repo.execs[e.ID] = e
	}
	parent := repo.execs[fmt.Sprintf("e%d", triggers.MaxChainHops)]
	parent.Script = []byte(`"parent-run"`)
	parent.InputValues = map[string]string{"env": "schedule-override"}
	sched, user := "s1", "u1"
	parent.ScheduleID, parent.TriggeredByUserID, parent.Priority = &sched, &user, 7

	term := newTerminalizer(memstate.NewConcurrencyChecker(nil), &fakePublisher{}, nil)
	deps := PostEffectsDeps{Tasks: repo, Triggers: repo, Execs: repo, Inserter: repo}
	fail := Terminal{Status: domain.ExecutionStatusErr}
	term.RunPostEffects(context.Background(), deps, "org1", parent, repo.task, fail)
	if len(repo.inserted) != 1 {
		t.Fatalf("inserted %d rows, want only the retry (a retried run fires no trigger)", len(repo.inserted))
	}
	child := repo.inserted[0]
	if child.TriggeredByExecutionID == nil || *child.TriggeredByExecutionID != *parent.TriggeredByExecutionID {
		t.Errorf("retry TriggeredByExecutionID = %v, want the parent's", child.TriggeredByExecutionID)
	}
	if child.InputValues["env"] != "schedule-override" || string(child.Script) != `"parent-run"` {
		t.Errorf("retry replayed inputs=%v script=%s, want the parent's", child.InputValues, child.Script)
	}
	if child.ScheduleID == nil || *child.ScheduleID != sched || child.TriggeredByUserID == nil || *child.TriggeredByUserID != user || child.Priority != 7 {
		t.Errorf("retry schedule=%v user=%v priority=%d, want the parent's", child.ScheduleID, child.TriggeredByUserID, child.Priority)
	}

	// The retry fails too: its retry budget is spent and it is still at the
	// hop limit, so nothing more may be inserted.
	term.RunPostEffects(context.Background(), deps, "org1", child, repo.task, fail)
	if len(repo.inserted) != 1 {
		t.Fatalf("retry at the hop limit expanded triggers: %d rows inserted", len(repo.inserted))
	}
}

// A runner's plain task retries failed runs from maxRetries alone (its
// restartPolicy is for services); a Station task's policy, or an operator's
// override of it, still decides.
func TestRunPostEffects_RunnerTaskRetriesFromMaxRetries(t *testing.T) {
	maxRetries, sync := 1, "sync-1"
	for _, tc := range []struct {
		name  string
		task  domain.Task
		retry bool
	}{
		{"runner task", domain.Task{Sync: &sync, RestartPolicy: domain.RestartNever}, true},
		{"runner task, policy overridden", domain.Task{Sync: &sync, RestartPolicy: domain.RestartNever, OverriddenFields: []string{domain.OverrideRestartPolicy}}, false},
		{"station task", domain.Task{RestartPolicy: domain.RestartNever}, false},
	} {
		task := tc.task
		task.ID, task.RunnerID, task.Enabled, task.MaxRetries = "t1", "r1", true, &maxRetries
		repo := &chainRepo{execs: map[string]domain.Execution{"e0": {ID: "e0", TaskID: "t1"}}, task: task}
		term := newTerminalizer(memstate.NewConcurrencyChecker(nil), &fakePublisher{}, nil)
		deps := PostEffectsDeps{Tasks: repo, Triggers: repo, Execs: repo, Inserter: repo}
		term.RunPostEffects(context.Background(), deps, "org1", repo.execs["e0"], task, Terminal{Status: domain.ExecutionStatusErr})
		if got := len(repo.inserted) == 1; got != tc.retry {
			t.Errorf("%s: retried = %v, want %v", tc.name, got, tc.retry)
		}
	}
}
