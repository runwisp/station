package triggers

import (
	"context"
	"log/slog"
	"strconv"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

type fakeTriggerRepo struct {
	bySource map[string][]domain.TaskTrigger
}

func (f *fakeTriggerRepo) ListTaskTriggersBySource(_ context.Context, source string) ([]domain.TaskTrigger, error) {
	return f.bySource[source], nil
}

type fakeTaskRepo struct {
	tasks     map[string]domain.Task
	runnerOff map[string]bool
}

// GetRunnerByID answers enabled unless the runner is in runnerOff.
func (f *fakeTaskRepo) GetRunnerByID(_ context.Context, id string) (domain.Runner, error) {
	return domain.Runner{ID: id, Enabled: !f.runnerOff[id]}, nil
}

func (f *fakeTaskRepo) GetTaskByID(_ context.Context, id string) (domain.Task, error) {
	t, ok := f.tasks[id]
	if !ok {
		return domain.Task{}, core.ErrNotFound
	}
	return t, nil
}

type fakeExecRepo struct {
	execs    map[string]domain.Execution
	inserted []domain.Execution
}

func (f *fakeExecRepo) GetExecutionByID(_ context.Context, id string) (domain.Execution, error) {
	e, ok := f.execs[id]
	if !ok {
		return domain.Execution{}, core.ErrNotFound
	}
	return e, nil
}

// fakeInserter wraps fakeExecRepo as the retention.Inserter shape.
// Retention and the queue cap themselves are exercised in
// internal/services/scheduler/retention; full marks tasks whose queue is at
// its cap, and capped records what InsertCapped was asked to insert.
type fakeInserter struct {
	repo   *fakeExecRepo
	full   map[string]bool
	capped []string
}

func (f *fakeInserter) Insert(_ context.Context, exec domain.Execution, _ domain.Task) (domain.Execution, error) {
	f.repo.inserted = append(f.repo.inserted, exec)
	return exec, nil
}

func (f *fakeInserter) InsertCapped(ctx context.Context, exec domain.Execution, task domain.Task) (domain.Execution, bool, error) {
	f.capped = append(f.capped, task.ID)
	if f.full[task.ID] {
		return domain.Execution{}, false, nil
	}
	row, err := f.Insert(ctx, exec, task)
	return row, err == nil, err
}

func TestExpand_SuccessFiresMatchingTriggers(t *testing.T) {
	parent := domain.Execution{
		ID:     "p1",
		TaskID: "src",
		Status: domain.ExecutionStatusOK,
	}
	tr := &fakeTriggerRepo{bySource: map[string][]domain.TaskTrigger{
		"src": {
			{SourceTaskID: "src", TargetTaskID: "tgt-ok", Condition: domain.TaskTriggerOnSuccess},
			{SourceTaskID: "src", TargetTaskID: "tgt-fail", Condition: domain.TaskTriggerOnFailure},
			{SourceTaskID: "src", TargetTaskID: "tgt-any", Condition: domain.TaskTriggerAlways},
		},
	}}
	tasks := &fakeTaskRepo{tasks: map[string]domain.Task{
		"tgt-ok":   {ID: "tgt-ok", RunnerID: "r1", Enabled: true},
		"tgt-fail": {ID: "tgt-fail", RunnerID: "r1", Enabled: true},
		"tgt-any":  {ID: "tgt-any", RunnerID: "r1", Enabled: true},
	}}
	execs := &fakeExecRepo{execs: map[string]domain.Execution{}}

	clock := timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	e := Expander{Triggers: tr, Tasks: tasks, Execs: execs, Inserter: &fakeInserter{repo: execs}, Clock: clock, Logger: slog.Default()}
	got, err := e.Expand(context.Background(), parent)
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 children (success+always), got %d", len(got))
	}
	gotTargets := map[string]bool{got[0].TaskID: true, got[1].TaskID: true}
	if !gotTargets["tgt-ok"] || !gotTargets["tgt-any"] {
		t.Errorf("unexpected targets: %v", gotTargets)
	}
	if got[0].TriggeredBy != domain.TriggerCodeSuccess {
		t.Errorf("triggeredBy=%q want %q", got[0].TriggeredBy, domain.TriggerCodeSuccess)
	}
	if got[0].TriggeredByExecutionID == nil || *got[0].TriggeredByExecutionID != "p1" {
		t.Errorf("triggeredByExecutionID not set to parent")
	}
}

func TestExpand_SkipsOutOfSyncTarget(t *testing.T) {
	parent := domain.Execution{
		ID:     "p1",
		TaskID: "src",
		Status: domain.ExecutionStatusOK,
	}
	tr := &fakeTriggerRepo{bySource: map[string][]domain.TaskTrigger{
		"src": {
			{SourceTaskID: "src", TargetTaskID: "tgt-live", Condition: domain.TaskTriggerOnSuccess},
			{SourceTaskID: "src", TargetTaskID: "tgt-gone", Condition: domain.TaskTriggerOnSuccess},
			{SourceTaskID: "src", TargetTaskID: "tgt-paused", Condition: domain.TaskTriggerOnSuccess},
		},
	}}
	tasks := &fakeTaskRepo{tasks: map[string]domain.Task{
		"tgt-live":   {ID: "tgt-live", RunnerID: "r1", Enabled: true},
		"tgt-gone":   {ID: "tgt-gone", RunnerID: "r1", Enabled: true, DeletedAt: &time.Time{}},
		"tgt-paused": {ID: "tgt-paused", RunnerID: "r-off", Enabled: true},
	}, runnerOff: map[string]bool{"r-off": true}}
	execs := &fakeExecRepo{execs: map[string]domain.Execution{}}

	clock := timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	e := Expander{Triggers: tr, Tasks: tasks, Execs: execs, Inserter: &fakeInserter{repo: execs}, Clock: clock, Logger: slog.Default()}
	got, err := e.Expand(context.Background(), parent)
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}
	if len(got) != 1 || got[0].TaskID != "tgt-live" {
		t.Fatalf("expected only the in-sync target on an enabled runner to fire, got %+v", got)
	}
}

func TestExpand_FailureCondition(t *testing.T) {
	parent := domain.Execution{
		ID:     "p1",
		TaskID: "src",
		Status: domain.ExecutionStatusErr,
	}
	tr := &fakeTriggerRepo{bySource: map[string][]domain.TaskTrigger{
		"src": {
			{SourceTaskID: "src", TargetTaskID: "tgt-ok", Condition: domain.TaskTriggerOnSuccess},
			{SourceTaskID: "src", TargetTaskID: "tgt-fail", Condition: domain.TaskTriggerOnFailure},
		},
	}}
	tasks := &fakeTaskRepo{tasks: map[string]domain.Task{
		"tgt-fail": {ID: "tgt-fail", RunnerID: "r1", Enabled: true},
	}}
	execs := &fakeExecRepo{execs: map[string]domain.Execution{}}

	clock := timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	e := Expander{Triggers: tr, Tasks: tasks, Execs: execs, Inserter: &fakeInserter{repo: execs}, Clock: clock, Logger: slog.Default()}
	got, err := e.Expand(context.Background(), parent)
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}
	if len(got) != 1 || got[0].TaskID != "tgt-fail" {
		t.Fatalf("expected tgt-fail, got %+v", got)
	}
	if got[0].TriggeredBy != domain.TriggerCodeFailure {
		t.Errorf("triggeredBy=%q want %q", got[0].TriggeredBy, domain.TriggerCodeFailure)
	}
}

func TestExpand_DepthCapped(t *testing.T) {
	// Build chain: e0 → e1 → ... → e10, where each e[i].TriggeredByExecutionID = e[i-1].
	chain := map[string]domain.Execution{}
	var prevID *string
	for i := 0; i <= MaxChainHops; i++ {
		id := "e" + strconv.Itoa(i)
		chain[id] = domain.Execution{
			ID:                     id,
			TaskID:                 "src",
			Status:                 domain.ExecutionStatusOK,
			TriggeredByExecutionID: prevID,
		}
		idCopy := id
		prevID = &idCopy
	}
	parent := chain["e"+strconv.Itoa(MaxChainHops)]

	tr := &fakeTriggerRepo{bySource: map[string][]domain.TaskTrigger{
		"src": {{SourceTaskID: "src", TargetTaskID: "tgt", Condition: domain.TaskTriggerOnSuccess}},
	}}
	tasks := &fakeTaskRepo{tasks: map[string]domain.Task{
		"tgt": {ID: "tgt", RunnerID: "r1", Enabled: true},
	}}
	execs := &fakeExecRepo{execs: chain}

	clock := timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	e := Expander{Triggers: tr, Tasks: tasks, Execs: execs, Inserter: &fakeInserter{repo: execs}, Clock: clock, Logger: slog.Default()}
	got, err := e.Expand(context.Background(), parent)
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("expected no expansion at max depth, got %d children", len(got))
	}
	if len(execs.inserted) != 0 {
		t.Errorf("no rows should be inserted at max depth, got %d", len(execs.inserted))
	}
}

func TestExpand_DepthBelowCapExpands(t *testing.T) {
	// Chain depth 2 (root + e1 + parent=e2): well under the cap.
	parentID := "e1"
	parent := domain.Execution{
		ID:                     "e2",
		TaskID:                 "src",
		Status:                 domain.ExecutionStatusOK,
		TriggeredByExecutionID: &parentID,
	}
	rootID := "e0"
	chain := map[string]domain.Execution{
		"e1": {
			ID:                     "e1",
			TaskID:                 "src",
			TriggeredByExecutionID: &rootID,
		},
		"e0": {ID: "e0"},
	}
	tr := &fakeTriggerRepo{bySource: map[string][]domain.TaskTrigger{
		"src": {{SourceTaskID: "src", TargetTaskID: "tgt", Condition: domain.TaskTriggerOnSuccess}},
	}}
	tasks := &fakeTaskRepo{tasks: map[string]domain.Task{
		"tgt": {ID: "tgt", RunnerID: "r1", Enabled: true},
	}}
	execs := &fakeExecRepo{execs: chain}

	clock := timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	e := Expander{Triggers: tr, Tasks: tasks, Execs: execs, Inserter: &fakeInserter{repo: execs}, Clock: clock, Logger: slog.Default()}
	got, err := e.Expand(context.Background(), parent)
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}
	if len(got) != 1 {
		t.Errorf("expected 1 child at depth 2, got %d", len(got))
	}
}

// A stopped or skipped parent neither succeeded nor failed: only "always"
// targets fire, and the child is failure-triggered.
func TestExpand_StoppedOrSkippedFiresOnlyAlways(t *testing.T) {
	for _, status := range []domain.ExecutionStatus{domain.ExecutionStatusStopped, domain.ExecutionStatusSkip} {
		t.Run(string(status), func(t *testing.T) {
			tr := &fakeTriggerRepo{bySource: map[string][]domain.TaskTrigger{
				"src": {
					{SourceTaskID: "src", TargetTaskID: "tgt-ok", Condition: domain.TaskTriggerOnSuccess},
					{SourceTaskID: "src", TargetTaskID: "tgt-fail", Condition: domain.TaskTriggerOnFailure},
					{SourceTaskID: "src", TargetTaskID: "tgt-any", Condition: domain.TaskTriggerAlways},
				},
			}}
			tasks := &fakeTaskRepo{tasks: map[string]domain.Task{
				"tgt-ok":   {ID: "tgt-ok", RunnerID: "r1", Enabled: true},
				"tgt-fail": {ID: "tgt-fail", RunnerID: "r1", Enabled: true},
				"tgt-any":  {ID: "tgt-any", RunnerID: "r1", Enabled: true},
			}}
			execs := &fakeExecRepo{execs: map[string]domain.Execution{}}
			clock := timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
			e := Expander{Triggers: tr, Tasks: tasks, Execs: execs, Inserter: &fakeInserter{repo: execs}, Clock: clock, Logger: slog.Default()}
			got, err := e.Expand(context.Background(), domain.Execution{ID: "p1", TaskID: "src", Status: status})
			if err != nil {
				t.Fatalf("Expand: %v", err)
			}
			if len(got) != 1 || got[0].TaskID != "tgt-any" {
				t.Fatalf("children = %+v, want only tgt-any", got)
			}
			if got[0].TriggeredBy != domain.TriggerCodeFailure {
				t.Errorf("triggeredBy = %q, want %q", got[0].TriggeredBy, domain.TriggerCodeFailure)
			}
		})
	}
}

// A disabled target never fires, and a target whose queue is at its
// maxQueueSize gets no child: chains respect the same gates as a cron fire.
func TestExpand_SkipsDisabledAndCappedTargets(t *testing.T) {
	tr := &fakeTriggerRepo{bySource: map[string][]domain.TaskTrigger{
		"src": {
			{SourceTaskID: "src", TargetTaskID: "tgt-live", Condition: domain.TaskTriggerOnSuccess},
			{SourceTaskID: "src", TargetTaskID: "tgt-off", Condition: domain.TaskTriggerOnSuccess},
			{SourceTaskID: "src", TargetTaskID: "tgt-full", Condition: domain.TaskTriggerOnSuccess},
		},
	}}
	tasks := &fakeTaskRepo{tasks: map[string]domain.Task{
		"tgt-live": {ID: "tgt-live", RunnerID: "r1", Enabled: true},
		"tgt-off":  {ID: "tgt-off", RunnerID: "r1"},
		"tgt-full": {ID: "tgt-full", RunnerID: "r1", Enabled: true},
	}}
	execs := &fakeExecRepo{execs: map[string]domain.Execution{}}
	ins := &fakeInserter{repo: execs, full: map[string]bool{"tgt-full": true}}
	clock := timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	e := Expander{Triggers: tr, Tasks: tasks, Execs: execs, Inserter: ins, Clock: clock, Logger: slog.Default()}
	got, err := e.Expand(context.Background(), domain.Execution{ID: "p1", TaskID: "src", Status: domain.ExecutionStatusOK})
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}
	if len(got) != 1 || got[0].TaskID != "tgt-live" || len(execs.inserted) != 1 {
		t.Fatalf("children = %+v (inserted %d), want only tgt-live", got, len(execs.inserted))
	}
	if len(ins.capped) != 2 {
		t.Errorf("InsertCapped calls = %v, want tgt-live and tgt-full (the disabled target never reaches it)", ins.capped)
	}
}

// A target that fails to load must not cost the other targets their run.
func TestExpand_FailingTargetDoesNotStopOthers(t *testing.T) {
	parent := domain.Execution{ID: "p1", TaskID: "src", Status: domain.ExecutionStatusOK}
	tr := &fakeTriggerRepo{bySource: map[string][]domain.TaskTrigger{
		"src": {
			{SourceTaskID: "src", TargetTaskID: "tgt-missing", Condition: domain.TaskTriggerOnSuccess},
			{SourceTaskID: "src", TargetTaskID: "tgt-ok", Condition: domain.TaskTriggerOnSuccess},
		},
	}}
	tasks := &fakeTaskRepo{tasks: map[string]domain.Task{
		"tgt-ok": {ID: "tgt-ok", RunnerID: "r1", Enabled: true},
	}}
	execs := &fakeExecRepo{execs: map[string]domain.Execution{}}
	clock := timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	e := Expander{Triggers: tr, Tasks: tasks, Execs: execs, Inserter: &fakeInserter{repo: execs}, Clock: clock, Logger: slog.Default()}
	got, err := e.Expand(context.Background(), parent)
	if err == nil {
		t.Error("want the missing target's error reported")
	}
	if len(got) != 1 || got[0].TaskID != "tgt-ok" {
		t.Fatalf("want tgt-ok fired despite the failing target, got %+v", got)
	}
}
