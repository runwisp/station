package timex

import (
	"testing"
	"time"
)

func TestFakeClockNowAdvance(t *testing.T) {
	f := NewFake()
	start := f.Now()
	f.Advance(5 * time.Second)
	if got := f.Since(start); got != 5*time.Second {
		t.Fatalf("Since=%v want 5s", got)
	}
}

func TestFakeTimerFiresOnAdvance(t *testing.T) {
	f := NewFake()
	tm := f.NewTimer(time.Second)
	select {
	case <-tm.C():
		t.Fatal("timer fired before advance")
	default:
	}
	f.Advance(time.Second)
	select {
	case <-tm.C():
	default:
		t.Fatal("timer did not fire after advance")
	}
}

func TestFakeTimerStopBlocks(t *testing.T) {
	f := NewFake()
	tm := f.NewTimer(time.Second)
	if !tm.Stop() {
		t.Fatal("Stop should return true for active timer")
	}
	f.Advance(time.Second)
	select {
	case <-tm.C():
		t.Fatal("stopped timer fired")
	default:
	}
}

func TestFakeTimerResetReFires(t *testing.T) {
	f := NewFake()
	tm := f.NewTimer(time.Second)
	f.Advance(time.Second)
	<-tm.C()
	tm.Reset(2 * time.Second)
	f.Advance(2 * time.Second)
	select {
	case <-tm.C():
	default:
		t.Fatal("timer did not fire after reset")
	}
}

func TestFakeAfter(t *testing.T) {
	f := NewFake()
	ch := f.After(time.Second)
	f.Advance(time.Second)
	select {
	case <-ch:
	default:
		t.Fatal("After channel did not receive")
	}
}

func TestFakeSetForward(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	f := NewFakeAt(at)
	tm := f.NewTimer(time.Hour)
	f.Set(at.Add(time.Hour))
	select {
	case <-tm.C():
	default:
		t.Fatal("Set forward did not fire timer")
	}
}

func TestFakeSetBackwardsPanics(t *testing.T) {
	f := NewFakeAt(time.Unix(100, 0))
	defer func() {
		if recover() == nil {
			t.Fatal("expected panic")
		}
	}()
	f.Set(time.Unix(50, 0))
}
