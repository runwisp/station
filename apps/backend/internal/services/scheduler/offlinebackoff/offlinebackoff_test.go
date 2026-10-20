package offlinebackoff

import (
	"testing"
	"time"
)

func TestNextDispatchAt_Schedule(t *testing.T) {
	now := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		attempts int
		wantAdd  time.Duration
	}{
		{-1, 1 * time.Minute}, // negative clamps to 0
		{0, 1 * time.Minute},
		{1, 5 * time.Minute},
		{2, 30 * time.Minute},
		{3, 1 * time.Hour},
		{4, 6 * time.Hour},
		{5, 24 * time.Hour},
		{6, 24 * time.Hour}, // saturates
		{7, 24 * time.Hour},
		{29, 24 * time.Hour},
	}
	for _, c := range cases {
		got := NextDispatchAt(c.attempts, now)
		want := now.Add(c.wantAdd)
		if !got.Equal(want) {
			t.Errorf("attempts=%d: got %v, want %v (delta %v)", c.attempts, got, want, c.wantAdd)
		}
	}
}

func TestMaxAttempts(t *testing.T) {
	if MaxAttempts != 30 {
		t.Errorf("MaxAttempts=%d, want 30", MaxAttempts)
	}
}
