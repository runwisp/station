package statewriter

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/platform/wire"
	"github.com/runwisp/station-backend/internal/testutil"
)

// TestHandle_TerminalRetryDefersTrigger pins that triggers fire on the final
// attempt only: a failure that inserts a retry hands the chain to that retry,
// so an on_failure target does not run while the task may still succeed.
func TestHandle_TerminalRetryDefersTrigger(t *testing.T) {
	exec := &testExecRepo{
		parent: domain.Execution{
			ID:           "p1",
			TaskID:       "task1",
			RunnerID:     "runner1",
			Status:       domain.ExecutionStatusRunning,
			RetryAttempt: 0,
		},
	}
	maxRetries := 2
	delay := 1_000
	policy := domain.RetryBackoffLinear
	task := &testTaskRepo{task: domain.Task{
		ID:       "task1",
		RunnerID: "runner1",
		Enabled:  true, RestartPolicy: domain.RestartOnFailure,
		MaxRetries:   &maxRetries,
		RetryDelay:   &delay,
		RetryBackoff: &policy,
	}}
	tr := &testTriggerRepo{rows: []domain.TaskTrigger{
		{SourceTaskID: "task1", TargetTaskID: "task2", Condition: domain.TaskTriggerOnFailure},
	}}
	// Trigger expansion will need to look up target task too.
	task.task.ID = "task1"
	taskRepo := &multiTaskRepo{tasks: map[string]domain.Task{
		"task1": task.task,
		"task2": {ID: "task2", RunnerID: "runner1", Enabled: true},
	}}
	conc := slotsHeld("runner1", "task1", 1)
	w := newWriter(&customFactory{exec: exec, task: taskRepo, trigger: tr}, conc, memstate.NewWakeIndex())

	if err := w.handle(context.Background(), msg.ExecutionUpdateEvent{
		OrgID:       "org1",
		ExecutionID: "p1",
		Status:      string(domain.ExecutionStatusErr),
	}); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if len(exec.terminal) != 1 || exec.terminal[0] != domain.ExecutionStatusErr {
		t.Errorf("terminal: %v", exec.terminal)
	}
	// Running rows hold a concurrency slot: terminalize must release it.
	if n := held(conc, "runner1", "task1"); n != 0 {
		t.Errorf("held=%d want 0", n)
	}
	// Expect: the retry only; the failure trigger waits for the final attempt.
	if len(exec.inserted) != 1 {
		t.Fatalf("inserted=%+v want only the retry", exec.inserted)
	}
	if e := exec.inserted[0]; e.RetryOfExecutionID == nil || *e.RetryOfExecutionID != "p1" {
		t.Errorf("inserted %+v, want the retry of p1", e)
	}
	if !exec.hasEvent(domain.ExecutionEventTerminal) {
		t.Errorf("missing terminal timeline event: %+v", exec.events)
	}
}

func TestHandle_OK_NoRetry_NoFailureTrigger(t *testing.T) {
	exec := &testExecRepo{
		parent: domain.Execution{ID: "p1", TaskID: "task1", RunnerID: "r1", Status: domain.ExecutionStatusRunning},
	}
	maxRetries := 3
	taskRepo := &multiTaskRepo{tasks: map[string]domain.Task{
		"task1": {ID: "task1", RunnerID: "r1", Enabled: true, RestartPolicy: domain.RestartOnFailure, MaxRetries: &maxRetries},
		"task2": {ID: "task2", RunnerID: "r1"},
	}}
	tr := &testTriggerRepo{rows: []domain.TaskTrigger{
		{SourceTaskID: "task1", TargetTaskID: "task2", Condition: domain.TaskTriggerOnFailure},
	}}
	w := newWriter(&customFactory{exec: exec, task: taskRepo, trigger: tr}, memstate.NewConcurrencyChecker(nil), memstate.NewWakeIndex())

	if err := w.handle(context.Background(), msg.ExecutionUpdateEvent{
		OrgID:       "org1",
		ExecutionID: "p1",
		Status:      string(domain.ExecutionStatusOK),
	}); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if len(exec.terminal) != 1 || exec.terminal[0] != domain.ExecutionStatusOK {
		t.Errorf("terminal: %v", exec.terminal)
	}
	if len(exec.inserted) != 0 {
		t.Errorf("expected no inserts on OK with on-failure policy + only failure trigger, got %d", len(exec.inserted))
	}
}

// A failed task read must abort before the terminal write commits: the row
// stays active, so the redelivered frame wins the transition and still runs
// the retry. Reading the task after the write lost the retry for good.
func TestHandle_TerminalTaskReadErrorRetriesBeforeCommit(t *testing.T) {
	exec := &testExecRepo{parent: domain.Execution{
		ID: "p1", TaskID: "task1", RunnerID: "r1", Status: domain.ExecutionStatusRunning,
	}}
	maxRetries := 1
	taskRepo := &multiTaskRepo{failReads: 1, tasks: map[string]domain.Task{
		"task1": {ID: "task1", RunnerID: "r1", Enabled: true, RestartPolicy: domain.RestartOnFailure, MaxRetries: &maxRetries},
	}}
	w := newWriter(&customFactory{exec: exec, task: taskRepo, trigger: &testTriggerRepo{}}, memstate.NewConcurrencyChecker(nil), memstate.NewWakeIndex())
	ev := msg.ExecutionUpdateEvent{OrgID: "org1", ExecutionID: "p1", Status: string(domain.ExecutionStatusErr)}

	if err := w.handle(context.Background(), ev); err == nil {
		t.Fatal("task read error must fail the delivery")
	}
	if exec.terminalCalls != 0 || exec.parent.Status != domain.ExecutionStatusRunning {
		t.Fatalf("row written before the task read succeeded: calls=%d status=%s", exec.terminalCalls, exec.parent.Status)
	}
	if err := w.handle(context.Background(), ev); err != nil {
		t.Fatalf("redelivery: %v", err)
	}
	if exec.parent.Status != domain.ExecutionStatusErr || len(exec.inserted) != 1 {
		t.Fatalf("redelivery: status=%s inserted=%d, want err + 1 retry", exec.parent.Status, len(exec.inserted))
	}
}

// TestHandle_TerminalFromOtherRunnerIgnored pins runner scoping: a runner
// reporting a terminal (or a late log archive) for an execution it was never
// given must not end it, release its slot or run its post-effects.
func TestHandle_TerminalFromOtherRunnerIgnored(t *testing.T) {
	exec := &testExecRepo{parent: domain.Execution{ID: "p1", TaskID: "task1", RunnerID: "r1", Status: domain.ExecutionStatusRunning}}
	conc := slotsHeld("r1", "task1", 1)
	w := newWriter(&customFactory{exec: exec, task: &multiTaskRepo{}, trigger: &testTriggerRepo{}}, conc, memstate.NewWakeIndex())
	if err := w.handle(context.Background(), msg.ExecutionUpdateEvent{
		OrgID: "org1", ExecutionID: "p1", RunnerID: "r2", Status: string(domain.ExecutionStatusErr),
		LogPath: "org1/2026-01/p1.log.gz",
	}); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if exec.terminalCalls != 0 || exec.parent.Status != domain.ExecutionStatusRunning || held(conc, "r1", "task1") != 1 {
		t.Fatalf("foreign terminal applied: calls=%d status=%s held=%d", exec.terminalCalls, exec.parent.Status, held(conc, "r1", "task1"))
	}
	// The owning runner's report still lands.
	if err := w.handle(context.Background(), msg.ExecutionUpdateEvent{
		OrgID: "org1", ExecutionID: "p1", RunnerID: "r1", Status: string(domain.ExecutionStatusOK),
	}); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if exec.parent.Status != domain.ExecutionStatusOK {
		t.Errorf("owner terminal: status=%s want ok", exec.parent.Status)
	}
}

// TestHandle_SecondTerminalUpdateAttachesLogArchive pins the fast-finish
// daemon flow: the pre-upload terminal update (no logPath) wins the guarded
// race and stores log_path NULL; the post-upload second update loses the
// race but attaches the archive coordinates to the terminal row.
func TestHandle_SecondTerminalUpdateAttachesLogArchive(t *testing.T) {
	exec := &testExecRepo{
		parent: domain.Execution{ID: "p1", TaskID: "task1", RunnerID: "r1", Status: domain.ExecutionStatusRunning},
	}
	w := newWriter(&customFactory{exec: exec, task: &multiTaskRepo{}, trigger: &testTriggerRepo{}}, memstate.NewConcurrencyChecker(nil), memstate.NewWakeIndex())
	var landed []string
	w.onArchive = func(orgID, executionID string) { landed = append(landed, orgID+"/"+executionID) }

	if err := w.handle(context.Background(), msg.ExecutionUpdateEvent{
		OrgID:       "org1",
		ExecutionID: "p1",
		Status:      string(domain.ExecutionStatusOK),
	}); err != nil {
		t.Fatalf("first terminal: %v", err)
	}
	if len(exec.terminal) != 1 {
		t.Fatalf("terminal transitions: %v", exec.terminal)
	}
	if exec.parent.LogPath != nil {
		t.Fatalf("logPath must be NULL before the upload finishes, got %q", *exec.parent.LogPath)
	}

	if err := w.handle(context.Background(), msg.ExecutionUpdateEvent{
		OrgID:       "org1",
		ExecutionID: "p1",
		Status:      string(domain.ExecutionStatusOK),
		LogPath:     "org1/2026-01/p1.log.gz",
		LogSize:     1234,
	}); err != nil {
		t.Fatalf("second terminal: %v", err)
	}
	if len(exec.terminal) != 1 {
		t.Errorf("second update must not re-terminalize: %v", exec.terminal)
	}
	if len(exec.attached) != 1 {
		t.Fatalf("attach calls: %v", exec.attached)
	}
	if exec.parent.LogPath == nil || *exec.parent.LogPath != "org1/2026-01/p1.log.gz" {
		t.Errorf("archive path not attached: %v", exec.parent.LogPath)
	}
	if exec.parent.LogSize == nil || *exec.parent.LogSize != 1234 {
		t.Errorf("archive size not attached: %v", exec.parent.LogSize)
	}
	if exec.terminalCalls != 1 {
		t.Errorf("duplicate frame against a terminal row must skip the guarded UPDATE: %d calls", exec.terminalCalls)
	}

	// The queued copy of the second frame: nothing left to write at all.
	data, err := wire.Encode(msg.ExecutionUpdateEvent{
		OrgID: "org1", ExecutionID: "p1", Status: string(domain.ExecutionStatusOK),
		LogPath: "org1/2026-01/p1.log.gz", LogSize: 1234,
	})
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if err := w.HandleReport(context.Background(), data); err != nil {
		t.Fatalf("queued copy: %v", err)
	}
	if exec.terminalCalls != 1 || len(exec.attached) != 1 {
		t.Errorf("queued duplicate wrote: terminalCalls=%d attached=%v", exec.terminalCalls, exec.attached)
	}
	// The log indexer hears of the archive once, when it was attached.
	if len(landed) != 1 || landed[0] != "org1/p1" {
		t.Errorf("archive landed calls = %v, want org1/p1 once", landed)
	}
}

// TestHandle_RejectsLogPathOutsideExecution pins the storage trust boundary:
// a daemon-reported path for another org or another execution is dropped, both
// when it wins the terminal race and when it arrives as a late attach.
func TestHandle_RejectsLogPathOutsideExecution(t *testing.T) {
	for _, path := range []string{
		"other-org/2026-01/p1.log.gz",
		"org1/2026-01/p2.log.gz",
	} {
		t.Run("win "+path, func(t *testing.T) {
			exec := &testExecRepo{parent: domain.Execution{ID: "p1", TaskID: "task1", RunnerID: "r1", Status: domain.ExecutionStatusRunning}}
			w := newWriter(&customFactory{exec: exec, task: &multiTaskRepo{}, trigger: &testTriggerRepo{}}, memstate.NewConcurrencyChecker(nil), memstate.NewWakeIndex())
			w.onArchive = func(_, id string) { t.Errorf("foreign path indexed for %s", id) }
			if err := w.handle(context.Background(), msg.ExecutionUpdateEvent{
				OrgID: "org1", ExecutionID: "p1", Status: string(domain.ExecutionStatusOK), LogPath: path,
			}); err != nil {
				t.Fatalf("terminal: %v", err)
			}
			if exec.parent.LogPath != nil {
				t.Errorf("foreign path stored: %q", *exec.parent.LogPath)
			}
		})
		t.Run("attach "+path, func(t *testing.T) {
			exec := &testExecRepo{parent: domain.Execution{ID: "p1", TaskID: "task1", RunnerID: "r1", Status: domain.ExecutionStatusRunning}}
			w := newWriter(&customFactory{exec: exec, task: &multiTaskRepo{}, trigger: &testTriggerRepo{}}, memstate.NewConcurrencyChecker(nil), memstate.NewWakeIndex())
			if err := w.handle(context.Background(), msg.ExecutionUpdateEvent{
				OrgID: "org1", ExecutionID: "p1", Status: string(domain.ExecutionStatusOK),
			}); err != nil {
				t.Fatalf("first terminal: %v", err)
			}
			if err := w.handle(context.Background(), msg.ExecutionUpdateEvent{
				OrgID: "org1", ExecutionID: "p1", Status: string(domain.ExecutionStatusOK), LogPath: path,
			}); err != nil {
				t.Fatalf("late terminal: %v", err)
			}
			if exec.parent.LogPath != nil || len(exec.attached) != 0 {
				t.Errorf("foreign path attached: path=%v attached=%v", exec.parent.LogPath, exec.attached)
			}
		})
	}
}

// TestHandle_SingleTerminalUpdateKeepsLogPath pins that one terminal update
// carrying logPath wins the race and stores the archive directly: no attach
// involved.
func TestHandle_SingleTerminalUpdateKeepsLogPath(t *testing.T) {
	exec := &testExecRepo{
		parent: domain.Execution{ID: "p1", TaskID: "task1", RunnerID: "r1", Status: domain.ExecutionStatusRunning},
	}
	w := newWriter(&customFactory{exec: exec, task: &multiTaskRepo{}, trigger: &testTriggerRepo{}}, memstate.NewConcurrencyChecker(nil), memstate.NewWakeIndex())
	var landed []string
	w.onArchive = func(orgID, executionID string) { landed = append(landed, orgID+"/"+executionID) }

	if err := w.handle(context.Background(), msg.ExecutionUpdateEvent{
		OrgID:       "org1",
		ExecutionID: "p1",
		Status:      string(domain.ExecutionStatusOK),
		LogPath:     "org1/2026-01/p1.log.gz",
		LogSize:     99,
	}); err != nil {
		t.Fatalf("terminal: %v", err)
	}
	if exec.parent.LogPath == nil || *exec.parent.LogPath != "org1/2026-01/p1.log.gz" {
		t.Errorf("winning update lost its logPath: %v", exec.parent.LogPath)
	}
	if len(exec.attached) != 0 {
		t.Errorf("attach must not run for a winning update: %v", exec.attached)
	}
	// The archive the winning frame attached is indexed too.
	if len(landed) != 1 || landed[0] != "org1/p1" {
		t.Errorf("archive landed calls = %v, want org1/p1 once", landed)
	}
}

func TestHandle_ReconciledEventSkipped(t *testing.T) {
	exec := &testExecRepo{
		parent: domain.Execution{ID: "p1", Status: domain.ExecutionStatusRunning},
	}
	w := newWriter(&customFactory{exec: exec, task: &multiTaskRepo{}, trigger: &testTriggerRepo{}}, memstate.NewConcurrencyChecker(nil), memstate.NewWakeIndex())
	if err := w.handle(context.Background(), msg.ExecutionUpdateEvent{
		OrgID:       "org1",
		ExecutionID: "p1",
		Status:      string(domain.ExecutionStatusCrashed),
		Reconciled:  true,
	}); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if len(exec.terminal) != 0 {
		t.Errorf("reconciled event must not write: %v", exec.terminal)
	}
}

// TestHandle_StreamedRunDropsChunks: a streamed run's chunk prefix survives
// the archive-less terminal update, the archive attach replaces it, and the
// chunks the runner reported are deleted; an archive recovered without a
// count deletes the whole prefix instead.
func TestHandle_StreamedRunDropsChunks(t *testing.T) {
	prefix := "org1/chunks/p1/"
	for _, c := range []struct {
		name   string
		chunks *int
		want   []string
	}{
		{"reported count", new(2), []string{"org1/chunks/p1/000000.log.gz", "org1/chunks/p1/000001.log.gz"}},
		{"unknown count", nil, []string{prefix}},
		{"negative count", new(-1), []string{prefix}},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := prefix
			exec := &testExecRepo{parent: domain.Execution{ID: "p1", TaskID: "task1", RunnerID: "r1", Status: domain.ExecutionStatusRunning, LogPath: &p}}
			pub := &testutil.Archives{}
			w := New(Deps{
				Repos:       &customFactory{exec: exec, task: &multiTaskRepo{}, trigger: &testTriggerRepo{}},
				Concurrency: memstate.NewConcurrencyChecker(nil),
				Wake:        memstate.NewWakeIndex(),
				Archives:    pub,
				Clock:       timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)),
				Logger:      slog.Default(),
			})
			ok := msg.ExecutionUpdateEvent{OrgID: "org1", ExecutionID: "p1", Status: string(domain.ExecutionStatusOK)}
			if err := w.handle(context.Background(), ok); err != nil {
				t.Fatal(err)
			}
			if exec.parent.LogPath == nil || *exec.parent.LogPath != prefix || len(pub.Deletes) != 0 {
				t.Fatalf("after terminal: logPath=%v deletes=%v", exec.parent.LogPath, pub.Deletes)
			}
			ok.LogPath, ok.LogSize, ok.LogChunks = "org1/2026-01/p1.log.gz", 10, c.chunks
			if err := w.handle(context.Background(), ok); err != nil {
				t.Fatal(err)
			}
			if *exec.parent.LogPath != "org1/2026-01/p1.log.gz" {
				t.Errorf("archive not attached over the prefix: %q", *exec.parent.LogPath)
			}
			if len(pub.Deletes) != 1 || strings.Join(pub.Deletes[0], ",") != strings.Join(c.want, ",") {
				t.Errorf("deletes = %v, want %v", pub.Deletes, c.want)
			}
		})
	}
}
