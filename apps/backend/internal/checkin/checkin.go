// Package checkin holds the rules of check-ins, shared by the api (which
// records pings) and the scheduler (which notices missed ones): whether a
// ping is a scheduled run or a test, when the next one is expected, when it
// counts as missed, and what state a check-in is in.
//
// Pings never change a schedule. First pings are usually tests, so one that
// comes at no scheduled time proves the connection and nothing more.
package checkin

import (
	"sort"
	"strings"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/cron"
)

// KeepPings is how many recent pings each machine keeps.
const KeepPings = 100

// TestExpires is how long a machine that only ever sent tests is kept next to
// machines that ping on schedule.
const TestExpires = 7 * 24 * time.Hour

// OwnAlerts are the alerts a check-in raises itself. They resolve once none of
// its machines is alerted.
var OwnAlerts = []string{string(domain.KindCheckInFailed), string(domain.KindCheckInMissed)}

// Closed is the end reason of an all-clear that no ping brought: someone
// changed, removed or deleted what the alert was about.
const Closed = "closed"

const everyPrefix = "@every "

var evaluator = cron.NewEvaluator()

// interval is the gap of an "@every" schedule, 0 for any other.
func interval(c domain.CheckIn) time.Duration {
	s, ok := strings.CutPrefix(c.Cron, everyPrefix)
	if !ok {
		return 0
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0
	}
	return d
}

// AutoLate is how late a ping may be when nobody said: a tenth of the gap
// between two, at least a minute and at most an hour.
func AutoLate(gap time.Duration) time.Duration {
	return min(max(gap/10, time.Minute), time.Hour)
}

func allowed(c domain.CheckIn, gap time.Duration) time.Duration {
	if c.Late > 0 {
		return c.Late
	}
	return AutoLate(gap)
}

// early is how much before its time a ping still counts as that one: clocks
// differ a little.
func early(gap time.Duration) time.Duration { return min(gap/10, 5*time.Minute) }

// opens is when the pings that count as the one expected at fire start: a
// little early or, for a time the clocks jumped over, from the jump on, since
// cron runs the job right then.
func opens(c domain.CheckIn, fire time.Time, early time.Duration) time.Time {
	if jump, ok := evaluator.Skipped(c.Cron, c.Timezone, fire); ok {
		fire = jump
	}
	return fire.Add(-early)
}

// Window is when the ping expected at expected and due at due most likely came:
// around its time or, when the machine's last one came some time after its own
// (jobs ping when they end), up to twice as long after.
func Window(c domain.CheckIn, last, expected, due time.Time) (from, to time.Time) {
	const spare = 5 * time.Minute
	to = expected.Add(spare)
	if fire, _, ok := slot(c, last); ok && interval(c) == 0 {
		if took := last.Sub(fire); took <= due.Sub(expected) {
			to = expected.Add(max(spare, 2*took))
		}
	}
	if to.After(due) {
		to = due
	}
	return opens(c, expected, spare), to
}

// next returns the first scheduled time after t and the gap to the one after.
func next(c domain.CheckIn, t time.Time) (fire time.Time, gap time.Duration, ok bool) {
	fire, err := evaluator.Next(c.Cron, c.Timezone, t)
	if err != nil {
		return time.Time{}, 0, false
	}
	after, err := evaluator.Next(c.Cron, c.Timezone, fire)
	if err != nil {
		return time.Time{}, 0, false
	}
	return fire, after.Sub(fire), true
}

// AllowedLate is how late a ping may be under c's schedule from t on; 0 without one.
func AllowedLate(c domain.CheckIn, t time.Time) time.Duration {
	if c.Cron == "" {
		return 0
	}
	_, gap, ok := next(c, t)
	if !ok {
		return 0
	}
	return allowed(c, gap)
}

// maxLookBack bounds how far last searches: a yearly job's last time is found,
// one that never came up isn't looked for forever.
const maxLookBack = 5 * 366 * 24 * time.Hour

// Slots returns the last n expected times not after t, oldest first: what the
// history bars show. An interval has no fixed times, so its slots are the last
// n intervals up to t.
func Slots(c domain.CheckIn, t time.Time, n int) []time.Time {
	gap := interval(c)
	if gap == 0 {
		return fires(c, t, n)
	}
	out := make([]time.Time, n)
	for i := range out {
		out[i] = t.Add(-gap * time.Duration(n-i))
	}
	return out
}

// SlotOf returns the index of the slot a ping at t belongs to, -1 for none.
func SlotOf(c domain.CheckIn, slots []time.Time, t time.Time) int {
	if interval(c) == 0 && len(slots) > 1 {
		e := early(slots[len(slots)-1].Sub(slots[len(slots)-2]))
		return sort.Search(len(slots), func(i int) bool { return opens(c, slots[i], e).After(t) }) - 1
	}
	return sort.Search(len(slots), func(i int) bool { return slots[i].After(t) }) - 1
}

// fires returns the last n scheduled times not after t, oldest first (fewer
// when the schedule has fewer).
func fires(c domain.CheckIn, t time.Time, n int) []time.Time {
	if c.Cron == "" {
		return nil
	}
	_, gap, ok := next(c, t)
	if !ok {
		return nil
	}
	var out []time.Time
	for back := gap * time.Duration(n); ; back *= 4 {
		out = out[:0]
		for f := t.Add(-back); ; {
			var err error
			if f, err = evaluator.Next(c.Cron, c.Timezone, f); err != nil || f.After(t) {
				break
			}
			out = append(out, f)
		}
		if len(out) >= n {
			return out[len(out)-n:]
		}
		if back > maxLookBack {
			return out
		}
	}
}

// slot is the scheduled time a ping at t belongs to: the last one, or the one
// just ahead when t is only a little early (see opens). gap is the one after it.
func slot(c domain.CheckIn, t time.Time) (fire time.Time, gap time.Duration, ok bool) {
	if f, g, ok := next(c, t); ok && !opens(c, f, early(g)).After(t) {
		return f, g, true
	}
	fs := fires(c, t, 1)
	if len(fs) == 0 {
		return time.Time{}, 0, false
	}
	_, gap, ok = next(c, fs[0].Add(-time.Millisecond))
	return fs[0], gap, ok
}

// Ping is what a ping means for the machine it came from.
type Ping struct {
	// Joined: the machine is expected from now on (or was already).
	Joined bool
	// OffSchedule: it came at no scheduled time.
	OffSchedule bool
	// Slot is the time it was expected, zero when it wasn't.
	Slot time.Time
	// Late is how late it came, when over what is allowed.
	Late time.Duration
}

// Judge says what a ping at t from h means; h is the machine as it was before
// (the zero value for a new one).
func Judge(c domain.CheckIn, h domain.CheckInHost, t time.Time) Ping {
	if c.Cron == "" {
		return Ping{}
	}
	gap := interval(c)
	if gap > 0 {
		// Any ping restarts the count, so any ping counts.
		p := Ping{Joined: true}
		if h.LastPingAt.IsZero() {
			return p
		}
		slot := h.LastPingAt.Add(gap)
		if late := t.Sub(slot); late >= 0 && late <= gap/2 {
			p.Slot = slot
			if late > allowed(c, gap) && expecting(h, slot) {
				p.Late = late
			}
		}
		return p
	}
	fire, gap, ok := slot(c, t)
	if !ok {
		return Ping{Joined: h.Joined, OffSchedule: true}
	}
	late := t.Sub(fire)
	if late <= allowed(c, gap) {
		return Ping{Joined: true, Slot: fire}
	}
	// A long job pings when it ends, so past the allowed delay it may still be
	// this run: when one was expected or it is always this late, and closer to
	// this run than to the next.
	if late <= gap/2 && (expecting(h, fire) || sameDelay(c, h, fire, late)) {
		return Ping{Joined: true, Slot: fire, Late: late}
	}
	return Ping{Joined: h.Joined, OffSchedule: true}
}

// expecting reports whether h's ping of fire was still outstanding: waited
// for, or counted as missed (deadlines past fire are missed since).
func expecting(h domain.CheckInHost, fire time.Time) bool {
	return (h.ExpectedAt != nil && !h.ExpectedAt.After(fire)) ||
		(h.LastMissedAt != nil && !h.LastMissedAt.Before(fire))
}

// sameDelay reports whether h's last ping came just as late after an earlier
// time. A machine whose job always takes that long joins with its second run,
// though it never pinged within the allowed delay.
func sameDelay(c domain.CheckIn, h domain.CheckInHost, fire time.Time, late time.Duration) bool {
	if h.LastPingAt.IsZero() {
		return false
	}
	prev, gap, ok := slot(c, h.LastPingAt)
	if !ok || !prev.Before(fire) {
		return false
	}
	return (late - h.LastPingAt.Sub(prev)).Abs() <= allowed(c, gap)
}

// Rejoin says whether a machine is expected under a schedule that was just
// set: it was before, or its last ping was recent and on the new schedule.
func Rejoin(c domain.CheckIn, h domain.CheckInHost, now time.Time) bool {
	if h.Joined || c.Cron == "" {
		return h.Joined
	}
	_, gap, ok := next(c, now)
	return ok && now.Sub(h.LastPingAt) < 2*gap && Judge(c, domain.CheckInHost{}, h.LastPingAt).Joined
}

// Deadline is the next ping expected from a machine that last pinged at last,
// and when it counts as missed: the first one that isn't already too late at
// now. Nil while nothing is expected.
func Deadline(c domain.CheckIn, last, now time.Time) (expected, due *time.Time) {
	if c.Disabled || c.Cron == "" {
		return nil, nil
	}
	if gap := interval(c); gap > 0 {
		e, late := last.Add(gap), allowed(c, gap)
		if behind := now.Sub(e.Add(late)); behind >= 0 {
			e = e.Add((behind/gap + 1) * gap)
		}
		d := e.Add(late)
		return &e, &d
	}
	// The scheduled time last belongs to is done, also when it came early.
	from := last
	if fire, _, ok := slot(c, last); ok && fire.After(from) {
		from = fire
	}
	if t := now.Add(-AllowedLate(c, now)); t.After(from) {
		from = t
	}
	for range 100 { // a delay longer than the gap skips the ones overdue
		e, gap, ok := next(c, from)
		if !ok {
			return nil, nil
		}
		if d := e.Add(allowed(c, gap)); d.After(now) {
			return &e, &d
		}
		from = e
	}
	return nil, nil
}

// HostState is a machine's state at now.
func HostState(c domain.CheckIn, h domain.CheckInHost, now time.Time) domain.CheckInState {
	switch {
	case c.Disabled:
		return domain.CheckInDisabled
	case h.MissedAt != nil || (h.DueAt != nil && !now.Before(*h.DueAt)):
		return domain.CheckInMissed
	case h.LastExitCode != 0:
		return domain.CheckInFailed
	case c.Cron == "":
		return domain.CheckInNoSchedule
	case !h.Joined:
		return domain.CheckInConnected
	case h.ExpectedAt != nil && now.After(*h.ExpectedAt):
		return domain.CheckInLate
	default:
		return domain.CheckInOK
	}
}

// rank orders states by how much they need people, most first. The list's SQL
// (ListCheckinPage) ranks the same way.
var rank = map[domain.CheckInState]int{
	domain.CheckInFailed:     0,
	domain.CheckInMissed:     1,
	domain.CheckInLate:       2,
	domain.CheckInNoSchedule: 3,
	domain.CheckInWaiting:    4,
	domain.CheckInConnected:  5,
	domain.CheckInOK:         6,
	domain.CheckInDisabled:   7,
}

// Rank is a state's place in the attention order (lower needs people more).
func Rank(s domain.CheckInState) int { return rank[s] }

// State is a check-in's state: its worst machine's. A machine that is down
// has its own alert and one that only sent tests isn't expected, so neither
// counts while others are left.
func State(c domain.CheckIn, hosts []domain.CheckInHost, now time.Time) domain.CheckInState {
	if c.Disabled {
		return domain.CheckInDisabled
	}
	if len(hosts) == 0 {
		return domain.CheckInWaiting
	}
	worst, down := domain.CheckInState(""), false
	for _, h := range hosts {
		s := HostState(c, h, now)
		switch {
		case h.Down:
			down = true
		case s == domain.CheckInConnected:
		case worst == "" || rank[s] < rank[worst]:
			worst = s
		}
	}
	switch {
	case worst != "":
		return worst
	case down:
		return domain.CheckInMissed
	default:
		return domain.CheckInConnected
	}
}
