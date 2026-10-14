// Package timex defines a Clock interface so business code never calls
// time.Now / time.NewTimer / time.After directly. Tests substitute FakeClock
// to drive time deterministically.
package timex

import "time"

// Clock is the time-source seam. System() returns a wall-clock implementation;
// FakeClock (fake.go) is the test double.
type Clock interface {
	Now() time.Time
	Since(t time.Time) time.Duration
	NewTimer(d time.Duration) Timer
	After(d time.Duration) <-chan time.Time
}

// Timer mirrors the subset of *time.Timer that callers need. Reset returns
// true if the timer was active, matching time.Timer semantics.
type Timer interface {
	C() <-chan time.Time
	Stop() bool
	Reset(d time.Duration) bool
}

type systemClock struct{}

// System returns a Clock backed by the standard time package.
func System() Clock { return systemClock{} }

func (systemClock) Now() time.Time                  { return time.Now() }
func (systemClock) Since(t time.Time) time.Duration { return time.Since(t) }
func (systemClock) After(d time.Duration) <-chan time.Time {
	return time.After(d)
}
func (systemClock) NewTimer(d time.Duration) Timer {
	return &systemTimer{t: time.NewTimer(d)}
}

type systemTimer struct{ t *time.Timer }

func (s *systemTimer) C() <-chan time.Time { return s.t.C }
func (s *systemTimer) Stop() bool          { return s.t.Stop() }
func (s *systemTimer) Reset(d time.Duration) bool {
	return s.t.Reset(d)
}
