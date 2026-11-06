package dispatchmgmt

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
)

func kinds(evs []domain.ExecutionEvent) []domain.ExecutionEventKind {
	out := make([]domain.ExecutionEventKind, len(evs))
	for i, ev := range evs {
		out[i] = ev.Kind
	}
	return out
}

func TestWithRowEvents_NewRowSynthesizes(t *testing.T) {
	t0 := time.UnixMilli(1_700_000_000_000)
	retryOf := "01PARENT"
	acked, started := t0.Add(2*time.Second), t0.Add(3*time.Second)
	exec := domain.Execution{
		ID: "01EXEC", CreatedAt: t0, TriggeredBy: domain.TriggerCodeManual,
		RetryOfExecutionID: &retryOf, DaemonAckedAt: &acked, StartedAt: &started,
	}
	stored := []domain.ExecutionEvent{
		{ID: "01EV1", ExecutionID: "01EXEC", TS: t0.Add(time.Second), Kind: domain.ExecutionEventDispatched},
		{ID: "01EV2", ExecutionID: "01EXEC", TS: t0.Add(5 * time.Second), Kind: domain.ExecutionEventTerminal},
	}
	got := withRowEvents(exec, stored)
	want := []domain.ExecutionEventKind{
		domain.ExecutionEventEnqueued, domain.ExecutionEventDispatched, domain.ExecutionEventDaemonAcked,
		domain.ExecutionEventRunning, domain.ExecutionEventTerminal,
	}
	if g := kinds(got); !slices.Equal(g, want) {
		t.Fatalf("kinds = %v want %v", g, want)
	}
	if got[0].ID != "01EXEC:enqueued" || got[0].Detail != `{"retryOf":"01PARENT","triggeredBy":"manual"}` {
		t.Errorf("enqueued = %+v", got[0])
	}
	if !got[3].TS.Equal(started) || got[3].ID != "01EXEC:running" {
		t.Errorf("running = %+v", got[3])
	}
}

// An old daemon's implicit ack is stamped on Station receipt of the running
// report, after started_at; it must still render before Running.
func TestWithRowEvents_ImplicitAckClampedToStart(t *testing.T) {
	t0 := time.UnixMilli(1_700_000_000_000)
	started, acked := t0.Add(time.Second), t0.Add(1100*time.Millisecond)
	exec := domain.Execution{ID: "01EXEC", CreatedAt: t0, TriggeredBy: domain.TriggerCodeManual, DaemonAckedAt: &acked, StartedAt: &started}
	got := withRowEvents(exec, nil)
	want := []domain.ExecutionEventKind{domain.ExecutionEventEnqueued, domain.ExecutionEventDaemonAcked, domain.ExecutionEventRunning}
	if g := kinds(got); !slices.Equal(g, want) {
		t.Fatalf("kinds = %v want %v", g, want)
	}
	if !got[1].TS.Equal(started) {
		t.Errorf("ack ts = %v want clamped to %v", got[1].TS, started)
	}
}

// A run looked up under another runner is not found: the live-tail stream
// would otherwise ask that runner's daemon for it.
func TestExecutionStatus_OtherRunnerNotFound(t *testing.T) {
	exec := domain.Execution{ID: "e1", RunnerID: "r1", Status: domain.ExecutionStatusRunning}
	svc := New(Deps{Repo: fakeRepoFor{repo: &fakeRepo{runner: domain.Runner{ID: "r1"}, exec: &exec}}})
	if st, err := svc.ExecutionStatus(context.Background(), "org1", "r1", "e1"); err != nil || st != domain.ExecutionStatusRunning {
		t.Fatalf("own runner: %v, %v", st, err)
	}
	if _, err := svc.ExecutionStatus(context.Background(), "org1", "r2", "e1"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("other runner: err = %v, want ErrNotFound", err)
	}
}
