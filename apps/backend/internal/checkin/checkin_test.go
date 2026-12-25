package checkin

import (
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
)

var daily = domain.CheckIn{Name: "backup", Cron: "0 3 * * *"}

func at(day, hour, minute int) time.Time {
	return time.Date(2026, 12, day, hour, minute, 0, 0, time.UTC)
}

func ptr(t time.Time) *time.Time { return &t }

func TestJudge(t *testing.T) {
	hourly := domain.CheckIn{Cron: "@every 1h0m0s"}
	waiting := domain.CheckInHost{Joined: true, LastPingAt: at(17, 3, 10), ExpectedAt: ptr(at(18, 3, 0)), DueAt: ptr(at(18, 4, 0))}
	missed := domain.CheckInHost{Joined: true, LastPingAt: at(17, 3, 10), ExpectedAt: ptr(at(19, 3, 0)), LastMissedAt: ptr(at(18, 4, 0))}
	for name, tc := range map[string]struct {
		c    domain.CheckIn
		h    domain.CheckInHost
		t    time.Time
		want Ping
	}{
		"no schedule":            {domain.CheckIn{}, domain.CheckInHost{}, at(18, 14, 0), Ping{}},
		"a test":                 {daily, domain.CheckInHost{}, at(18, 14, 0), Ping{OffSchedule: true}},
		"on time joins":          {daily, domain.CheckInHost{}, at(18, 3, 20), Ping{Joined: true, Slot: at(18, 3, 0)}},
		"a little early":         {daily, domain.CheckInHost{}, at(18, 2, 58), Ping{Joined: true, Slot: at(18, 3, 0)}},
		"by hand, once joined":   {daily, waiting, at(17, 14, 0), Ping{Joined: true, OffSchedule: true}},
		"long job, expected":     {daily, waiting, at(18, 5, 10), Ping{Joined: true, Slot: at(18, 3, 0), Late: 130 * time.Minute}},
		"long job, missed":       {daily, missed, at(18, 5, 10), Ping{Joined: true, Slot: at(18, 3, 0), Late: 130 * time.Minute}},
		"nearer the next run":    {daily, missed, at(18, 16, 0), Ping{Joined: true, OffSchedule: true}},
		"always as late":         {daily, domain.CheckInHost{LastPingAt: at(17, 5, 0)}, at(18, 5, 10), Ping{Joined: true, Slot: at(18, 3, 0), Late: 130 * time.Minute}},
		"two tests in a morning": {daily, domain.CheckInHost{LastPingAt: at(18, 9, 0)}, at(18, 9, 5), Ping{OffSchedule: true}},
		"interval, first":        {hourly, domain.CheckInHost{}, at(18, 14, 0), Ping{Joined: true}},
		"interval, late": {hourly, domain.CheckInHost{Joined: true, LastPingAt: at(18, 13, 0), ExpectedAt: ptr(at(18, 14, 0))},
			at(18, 14, 20), Ping{Joined: true, Slot: at(18, 14, 0), Late: 20 * time.Minute}},
	} {
		if got := Judge(tc.c, tc.h, tc.t); got != tc.want {
			t.Errorf("%s: %+v, want %+v", name, got, tc.want)
		}
	}
}

func TestDeadline(t *testing.T) {
	late2h := daily
	late2h.Late = 2 * time.Hour
	for name, tc := range map[string]struct {
		c             domain.CheckIn
		last, now     time.Time
		expected, due time.Time
	}{
		"after a run":            {daily, at(18, 3, 10), at(18, 3, 10), at(19, 3, 0), at(19, 4, 0)},
		"after an early run":     {daily, at(18, 2, 58), at(18, 2, 58), at(19, 3, 0), at(19, 4, 0)},
		"after a test":           {daily, at(17, 14, 0), at(17, 14, 0), at(18, 3, 0), at(18, 4, 0)},
		"after a miss":           {daily, at(16, 3, 0), at(18, 4, 0), at(19, 3, 0), at(19, 4, 0)},
		"long outage, one step":  {daily, at(1, 3, 0), at(18, 12, 0), at(19, 3, 0), at(19, 4, 0)},
		"set by hand":            {late2h, at(18, 3, 0), at(18, 3, 0), at(19, 3, 0), at(19, 5, 0)},
		"still allowed":          {late2h, at(17, 3, 0), at(18, 4, 30), at(18, 3, 0), at(18, 5, 0)},
		"interval":               {domain.CheckIn{Cron: "@every 1h0m0s"}, at(18, 3, 0), at(18, 3, 0), at(18, 4, 0), at(18, 4, 6)},
		"interval, after misses": {domain.CheckIn{Cron: "@every 1h0m0s"}, at(18, 3, 0), at(18, 6, 6), at(18, 7, 0), at(18, 7, 6)},
	} {
		e, d := Deadline(tc.c, tc.last, tc.now)
		if e == nil || !e.Equal(tc.expected) || !d.Equal(tc.due) {
			t.Errorf("%s: %v %v, want %v %v", name, e, d, tc.expected, tc.due)
		}
	}
	off := daily
	off.Disabled = true
	for _, c := range []domain.CheckIn{off, {}, {Cron: "0 0 30 2 *"}} {
		if e, d := Deadline(c, at(18, 3, 0), at(18, 3, 0)); e != nil || d != nil {
			t.Errorf("%+v expects %v %v", c, e, d)
		}
	}
}

// Clocks changing doesn't move or skip a run.
func TestDeadlineTimezone(t *testing.T) {
	c := domain.CheckIn{Cron: "0 3 * * *", Timezone: "Europe/Bratislava"}
	last := time.Date(2026, 10, 24, 1, 0, 0, 0, time.UTC) // 03:00 summer time
	e, _ := Deadline(c, last, last)
	if want := time.Date(2026, 10, 25, 2, 0, 0, 0, time.UTC); e == nil || !e.Equal(want) {
		t.Fatalf("expected %v, want %v", e, want)
	}
}

func TestRejoin(t *testing.T) {
	now := at(18, 12, 0)
	for name, tc := range map[string]struct {
		h    domain.CheckInHost
		want bool
	}{
		"was expected":        {domain.CheckInHost{Joined: true, LastPingAt: at(1, 9, 0)}, true},
		"already on schedule": {domain.CheckInHost{LastPingAt: at(18, 3, 5)}, true},
		"only a test":         {domain.CheckInHost{LastPingAt: at(18, 11, 0)}, false},
		"long gone":           {domain.CheckInHost{LastPingAt: at(10, 3, 5)}, false},
	} {
		if got := Rejoin(daily, tc.h, now); got != tc.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestState(t *testing.T) {
	now := at(18, 12, 0)
	past, future := ptr(at(18, 11, 0)), ptr(at(18, 13, 0))
	ok := domain.CheckInHost{Joined: true, ExpectedAt: future, DueAt: future}
	late := domain.CheckInHost{Joined: true, ExpectedAt: past, DueAt: future}
	overdue := domain.CheckInHost{Joined: true, ExpectedAt: past, DueAt: past}
	failed := domain.CheckInHost{Joined: true, LastExitCode: 2, ExpectedAt: future, DueAt: future}
	test := domain.CheckInHost{}
	down := overdue
	down.MissedAt, down.Down = past, true
	off := daily
	off.Disabled = true
	for name, tc := range map[string]struct {
		c     domain.CheckIn
		hosts []domain.CheckInHost
		want  domain.CheckInState
	}{
		"waiting":                 {daily, nil, domain.CheckInWaiting},
		"connected":               {daily, []domain.CheckInHost{test}, domain.CheckInConnected},
		"a test beside a run":     {daily, []domain.CheckInHost{test, ok}, domain.CheckInOK},
		"late":                    {daily, []domain.CheckInHost{ok, late}, domain.CheckInLate},
		"missed":                  {daily, []domain.CheckInHost{ok, late, overdue}, domain.CheckInMissed},
		"failed":                  {daily, []domain.CheckInHost{ok, overdue, failed}, domain.CheckInFailed},
		"a down machine's own":    {daily, []domain.CheckInHost{ok, down}, domain.CheckInOK},
		"nothing but down":        {daily, []domain.CheckInHost{down, test}, domain.CheckInMissed},
		"no schedule":             {domain.CheckIn{}, []domain.CheckInHost{test}, domain.CheckInNoSchedule},
		"no schedule, but failed": {domain.CheckIn{}, []domain.CheckInHost{{LastExitCode: 1}}, domain.CheckInFailed},
		"disabled":                {off, []domain.CheckInHost{overdue}, domain.CheckInDisabled},
	} {
		if got := State(tc.c, tc.hosts, now); got != tc.want {
			t.Errorf("%s: %s, want %s", name, got, tc.want)
		}
	}
}

func TestSlots(t *testing.T) {
	slots := Slots(daily, at(18, 12, 0), 3)
	if len(slots) != 3 || !slots[0].Equal(at(16, 3, 0)) || !slots[2].Equal(at(18, 3, 0)) {
		t.Fatalf("slots = %v", slots)
	}
	for want, ts := range map[int]time.Time{-1: at(15, 3, 0), 0: at(16, 3, 0), 1: at(17, 2, 58), 2: at(18, 5, 0)} {
		if got := SlotOf(daily, slots, ts); got != want {
			t.Errorf("slot of %v = %d, want %d", ts, got, want)
		}
	}
	if n := len(Slots(domain.CheckIn{Cron: "0 6 1 1 *"}, at(18, 12, 0), 2)); n != 2 {
		t.Errorf("yearly slots = %d", n)
	}
	if n := len(Slots(domain.CheckIn{Cron: "@every 5m0s"}, at(18, 12, 0), 30)); n != 30 {
		t.Errorf("interval slots = %d", n)
	}
}

// Clocks jump from 02:00 to 03:00 on 28 March 2027 in Prague. Cron runs a job
// of 02:30 at 03:00, other schedulers at 03:30: neither is a miss.
func TestSkippedHour(t *testing.T) {
	c := domain.CheckIn{Cron: "30 2 * * *", Timezone: "Europe/Prague"}
	loc, err := time.LoadLocation(c.Timezone)
	if err != nil {
		t.Fatal(err)
	}
	at := func(day, hour, minute int) time.Time { return time.Date(2027, 3, day, hour, minute, 5, 0, loc) }
	last := at(27, 2, 30)
	expected, due := Deadline(c, last, last)
	h := domain.CheckInHost{Joined: true, LastPingAt: last, ExpectedAt: expected, DueAt: due}
	for _, ping := range []time.Time{at(28, 3, 0), at(28, 3, 30)} {
		if p := Judge(c, h, ping); p.OffSchedule || p.Late != 0 || !p.Slot.Equal(*expected) {
			t.Errorf("ping at %s judged %+v, want the one of %s", ping, p, expected)
		}
		next, _ := Deadline(c, ping, ping)
		if want := at(29, 2, 30).Truncate(time.Minute); !next.Equal(want) {
			t.Errorf("after a ping at %s the next is expected %s, want %s", ping, next, want)
		}
	}
	// An ordinary day has no such leeway, nor has a job that runs every hour.
	if p := Judge(c, h, at(29, 2, 0)); !p.OffSchedule {
		t.Errorf("half an hour early on another day: %+v", p)
	}
	hourly := domain.CheckIn{Cron: "30 * * * *", Timezone: c.Timezone}
	if p := Judge(hourly, domain.CheckInHost{}, at(28, 3, 10)); !p.OffSchedule {
		t.Errorf("an hourly job at 03:10: %+v", p)
	}
}
