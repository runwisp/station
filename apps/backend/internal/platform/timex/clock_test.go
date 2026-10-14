package timex

import (
	"testing"
	"time"
)

func TestSystemClockNowAdvances(t *testing.T) {
	c := System()
	a := c.Now()
	time.Sleep(2 * time.Millisecond)
	b := c.Now()
	if !b.After(a) {
		t.Fatalf("expected b>a, got a=%v b=%v", a, b)
	}
}

func TestSystemTimerFires(t *testing.T) {
	c := System()
	tm := c.NewTimer(5 * time.Millisecond)
	defer tm.Stop()
	select {
	case <-tm.C():
	case <-time.After(time.Second):
		t.Fatal("system timer did not fire")
	}
}

func TestSystemTimerStopReset(t *testing.T) {
	c := System()
	tm := c.NewTimer(time.Hour)
	if !tm.Stop() {
		t.Fatal("Stop should report active")
	}
	tm.Reset(2 * time.Millisecond)
	select {
	case <-tm.C():
	case <-time.After(time.Second):
		t.Fatal("timer did not fire after reset")
	}
}

func TestSystemAfter(t *testing.T) {
	c := System()
	select {
	case <-c.After(2 * time.Millisecond):
	case <-time.After(time.Second):
		t.Fatal("After did not fire")
	}
}

func TestSystemSince(t *testing.T) {
	c := System()
	start := c.Now()
	time.Sleep(time.Millisecond)
	if c.Since(start) <= 0 {
		t.Fatal("Since should be positive")
	}
}
