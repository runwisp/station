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

