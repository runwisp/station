// Package cron is the one cron grammar and evaluator station uses: the api
// validates a task's expression with Validate, the scheduler computes fire
// times with Evaluator.Next. Both build on github.com/netresearch/go-cron with
// the parse options the RunWisp daemon uses, so an expression the daemon
// accepts is accepted here and fires at the same instants, DST days included.
package cron

import (
	"errors"
	"fmt"
	"math/bits"
	"time"

	gocron "github.com/netresearch/go-cron"
)

// ErrInvalid is returned when the cron expression cannot be parsed.
var ErrInvalid = errors.New("cron: invalid expression")

// ErrInvalidTimezone is returned when the timezone string is not
// loadable via time.LoadLocation.
var ErrInvalidTimezone = errors.New("cron: invalid timezone")

// parseOptions is the daemon's grammar: 5 fields, or 6 with a leading seconds
// field; descriptors (@daily, @every 1h30m); day-of-month and day-of-week
// ORed when both are restricted, as in vixie cron (go-cron ANDs them by
// default); and the Quartz-style L, LW, 15W and FRI#3 day specials.
const parseOptions = gocron.SecondOptional | gocron.Minute | gocron.Hour | gocron.Dom |
	gocron.Month | gocron.Dow | gocron.Descriptor | gocron.DowOrDom | gocron.Extended

var parser = gocron.MustNewParser(parseOptions)

// parse parses expr, rejecting the descriptors go-cron accepts but that never
// fire on their own (@manual, @triggered): their Next is the zero time, which
// the scheduler would read as a tick long overdue.
func parse(expr string) (gocron.Schedule, error) {
	sched, err := parser.Parse(expr)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrInvalid, expr, err)
	}
	if gocron.IsTriggered(sched) {
		return nil, fmt.Errorf("%w: %s never fires on its own", ErrInvalid, expr)
	}
	return sched, nil
}

// Validate reports whether expr is a cron expression the scheduler can run,
// rejecting one that parses but never matches a date (0 0 30 2 *).
func Validate(expr string) error {
	sched, err := parse(expr)
	if err != nil {
		return err
	}
	// A fixed origin, not the clock: whether some date matches doesn't depend
	// on when you ask, and go-cron searches a few years ahead of it.
	if sched.Next(time.Unix(0, 0).UTC()).IsZero() {
		return fmt.Errorf("%w: %s never matches a date", ErrInvalid, expr)
	}
	return nil
}

// WithinMinute reports whether a valid expr can fire more than once a minute.
func WithinMinute(expr string) bool {
	sched, _ := parse(expr)
	switch s := sched.(type) {
	case *gocron.SpecSchedule:
		const seconds = 1<<60 - 1 // the top bit marks a star
		return bits.OnesCount64(s.Second&seconds) > 1
	case gocron.ConstantDelaySchedule:
		return s.Delay < time.Minute
	}
	return false
}

// LoadZone is time.LoadLocation for a zone someone picked. It refuses "Local":
// that is whatever zone the station's host is in.
func LoadZone(tz string) (*time.Location, error) {
	if tz == "Local" {
		return nil, fmt.Errorf("%w: %s", ErrInvalidTimezone, tz)
	}
	return time.LoadLocation(tz)
}

// Evaluator computes fire times. It holds no state; one may be shared across
// goroutines.
type Evaluator struct{}

// NewEvaluator returns an Evaluator.
func NewEvaluator() *Evaluator { return &Evaluator{} }

// Next returns the first fire time strictly after `after` for expr, evaluated
// in tz (empty = UTC; a CRON_TZ= / TZ= prefix in expr wins). Returns
// ErrInvalid for an unparsable expression or one with no future fire time,
// and ErrInvalidTimezone for a bad tz.
//
// Calendar expressions follow the wall clock across DST changes, as the
// daemon does:
//   - A wall time a spring-forward skips still fires once, shifted forward by
//     the gap: 02:00 and 02:30 in a 02:00->03:00 gap fire at 03:00 and 03:30.
//   - A wall time a fall-back repeats fires once, at its first occurrence.
//
// @every intervals are elapsed time and ignore both.
func (e *Evaluator) Next(expr, tz string, after time.Time) (time.Time, error) {
	sched, loc, err := parseIn(expr, tz)
	if err != nil {
		return time.Time{}, err
	}
	var next time.Time
	if spec, ok := sched.(*gocron.SpecSchedule); ok {
		next = nextOnWallClock(spec, loc, after)
	} else {
		next = sched.Next(after.In(loc))
	}
	if next.IsZero() {
		return time.Time{}, fmt.Errorf("%w: %s has no fire time after %s", ErrInvalid, expr, after.UTC().Format(time.RFC3339))
	}
	return next.UTC(), nil
}

// Skipped returns when the clocks jumped forward past the wall time that fire,
// a fire time of expr, stands in for (03:00 for a 02:30 fired at 03:30), and
// false for any other fire time. Vixie cron runs such a job right after the
// jump, not at the shifted time.
func (e *Evaluator) Skipped(expr, tz string, fire time.Time) (jump time.Time, ok bool) {
	sched, loc, err := parseIn(expr, tz)
	if err != nil {
		return time.Time{}, false
	}
	spec, ok := sched.(*gocron.SpecSchedule)
	if !ok {
		return time.Time{}, false
	}
	return skippedAt(spec, loc, fire)
}

func parseIn(expr, tz string) (gocron.Schedule, *time.Location, error) {
	if tz == "" {
		tz = "UTC"
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %s: %w", ErrInvalidTimezone, tz, err)
	}
	sched, err := parse(expr)
	return sched, loc, err
}
