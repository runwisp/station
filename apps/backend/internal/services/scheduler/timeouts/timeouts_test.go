package timeouts

import (
	"testing"
	"time"
)

func TestDeadlineFor(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	ms := func(d time.Duration) *int { v := int(d / time.Millisecond); return &v }

	// A run with no timeout has no deadline: the reaper must never end it.
	for _, timeout := range []*int{nil, ms(0), ms(-5 * time.Minute)} {
		if got := DeadlineFor(now, timeout, nil); got != nil {
			t.Errorf("DeadlineFor(%v) = %v, want nil", timeout, got)
		}
	}
	got := DeadlineFor(now, ms(10*time.Minute), nil)
	if want := now.Add(10*time.Minute + DefaultGracefulStop + ExpectedTerminalGrace); got == nil || !got.Equal(want) {
		t.Errorf("got %v, want %v", got, want)
	}
	// A long gracefulStop extends the deadline: the daemon reports only after
	// the process exits or is killed at the end of that window.
	got = DeadlineFor(now, ms(10*time.Minute), ms(2*time.Minute))
	if want := now.Add(12*time.Minute + ExpectedTerminalGrace); got == nil || !got.Equal(want) {
		t.Errorf("gracefulStop: got %v, want %v", got, want)
	}
}

// The stop deadline honours the task's gracefulStop: a run given 60 s to shut
// down is not abandoned at a fixed 15 s.
func TestStopDeadline(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	sixty := 60_000
	if got, want := StopDeadline(now, &sixty), now.Add(75*time.Second); !got.Equal(want) {
		t.Errorf("60s gracefulStop: got %v, want %v", got, want)
	}
	if got, want := StopDeadline(now, nil), now.Add(20*time.Second); !got.Equal(want) {
		t.Errorf("default gracefulStop: got %v, want %v", got, want)
	}
}
