package cron

import (
	"errors"
	"testing"
	"time"
)

func TestNext_FiveField(t *testing.T) {
	e := NewEvaluator()
	at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	got, err := e.Next("*/5 * * * *", "UTC", at)
	if err != nil {
		t.Fatalf("Next: %v", err)
	}
	want := time.Date(2026, 1, 1, 12, 5, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestNext_BlankTzDefaultsToUTC(t *testing.T) {
	e := NewEvaluator()
	at := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	got, err := e.Next("0 12 * * *", "", at)
	if err != nil {
		t.Fatalf("Next: %v", err)
	}
	want := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Errorf("blank tz: got %v, want %v", got, want)
	}
}

func TestNext_TimezonePrague(t *testing.T) {
	e := NewEvaluator()
	// 02:30 UTC on a winter day = 03:30 Prague (CET +0100). Cron "30 3 * * *"
	// in Europe/Prague should match exactly that moment.
	at := time.Date(2026, 1, 14, 0, 0, 0, 0, time.UTC)
	got, err := e.Next("30 3 * * *", "Europe/Prague", at)
	if err != nil {
		t.Fatalf("Next: %v", err)
	}
	want := time.Date(2026, 1, 14, 2, 30, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Errorf("Prague: got %v, want %v", got, want)
	}
}

// newYork springs forward 2026-03-08 (02:00 EST -> 03:00 EDT) and falls back
// 2026-11-01 (02:00 EDT -> 01:00 EST).
func newYork(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

// fires lists the first n fire times after `after`, chaining Next the way the
// scheduler does.
func fires(t *testing.T, expr string, after time.Time, n int) []time.Time {
	t.Helper()
	e := NewEvaluator()
	var out []time.Time
	for range n {
		next, err := e.Next(expr, "America/New_York", after)
		if err != nil {
			t.Fatalf("Next(%q, %v): %v", expr, after, err)
		}
		out = append(out, next)
		after = next
	}
	return out
}

func assertFires(t *testing.T, got []time.Time, want ...time.Time) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d fires, want %d", len(got), len(want))
	}
	for i := range want {
		if !got[i].Equal(want[i]) {
			t.Errorf("fire %d: got %v, want %v", i, got[i].In(want[i].Location()), want[i])
		}
	}
}

// A wall time inside the spring-forward gap still fires that day, shifted
// forward by the gap, and the next day is untouched.
func TestNext_SpringForwardGap(t *testing.T) {
	ny := newYork(t)
	from := time.Date(2026, 3, 7, 12, 0, 0, 0, ny)

	assertFires(t, fires(t, "0 2 * * *", from, 2),
		time.Date(2026, 3, 8, 3, 0, 0, 0, ny), // first instant after the gap
		time.Date(2026, 3, 9, 2, 0, 0, 0, ny))
	assertFires(t, fires(t, "30 2 * * *", from, 2),
		time.Date(2026, 3, 8, 3, 30, 0, 0, ny), // 02:30 EST, as time.Date normalizes it
		time.Date(2026, 3, 9, 2, 30, 0, 0, ny))
	// 02:30 and 03:30 land on the same instant that day: one fire.
	assertFires(t, fires(t, "30 2,3 * * *", from, 3),
		time.Date(2026, 3, 8, 3, 30, 0, 0, ny),
		time.Date(2026, 3, 9, 2, 30, 0, 0, ny),
		time.Date(2026, 3, 9, 3, 30, 0, 0, ny))
}

// Gaps that aren't one whole hour: Santiago skips midnight to 01:00 on
// 2025-09-07, Lord Howe skips 02:00 to 02:30 on 2025-10-05.
func TestNext_OddGaps(t *testing.T) {
	for _, c := range []struct{ tz, expr, from, want string }{
		{"America/Santiago", "0 0 * * *", "2025-09-06T12:00:00-04:00", "2025-09-07T01:00:00-03:00"},
		{"America/Santiago", "@weekly", "2025-09-06T12:00:00-04:00", "2025-09-07T01:00:00-03:00"},
		{"Australia/Lord_Howe", "0 2 * * *", "2025-10-05T00:30:00+10:30", "2025-10-05T02:30:00+11:00"},
		{"Australia/Lord_Howe", "15 2 * * *", "2025-10-05T00:30:00+10:30", "2025-10-05T02:45:00+11:00"},
	} {
		from, _ := time.Parse(time.RFC3339, c.from)
		want, _ := time.Parse(time.RFC3339, c.want)
		got, err := NewEvaluator().Next(c.expr, c.tz, from)
		if err != nil {
			t.Fatalf("%s %q: %v", c.tz, c.expr, err)
		}
		if !got.Equal(want) {
			t.Errorf("%s %q: got %v, want %v", c.tz, c.expr, got, want)
		}
	}
}

// Asked from just after the gap (03:10 EDT), the 02:30 tick that fires at
// 03:30 is still ahead.
func TestNext_SpringForwardGap_FromAfterGap(t *testing.T) {
	ny := newYork(t)
	assertFires(t, fires(t, "30 2 * * *", time.Date(2026, 3, 8, 3, 10, 0, 0, ny), 1),
		time.Date(2026, 3, 8, 3, 30, 0, 0, ny))
}

// A wall time the fall-back repeats fires once, at its first occurrence.
func TestNext_FallBackRepeat(t *testing.T) {
	ny := newYork(t)
	from := time.Date(2026, 10, 31, 12, 0, 0, 0, ny)
	edt := time.FixedZone("EDT", -4*3600)

	assertFires(t, fires(t, "30 1 * * *", from, 2),
		time.Date(2026, 11, 1, 1, 30, 0, 0, edt),
		time.Date(2026, 11, 2, 1, 30, 0, 0, ny))
	// The repeated hour fires nothing a second time: 01:00 and 01:30 EDT, then
	// 02:00 EST.
	assertFires(t, fires(t, "*/30 * * * *", time.Date(2026, 11, 1, 0, 45, 0, 0, edt), 3),
		time.Date(2026, 11, 1, 1, 0, 0, 0, edt),
		time.Date(2026, 11, 1, 1, 30, 0, 0, edt),
		time.Date(2026, 11, 1, 2, 0, 0, 0, ny))
	// Asked from inside the repeat (01:10 EST), 01:30 has already fired.
	assertFires(t, fires(t, "30 1 * * *", time.Date(2026, 11, 1, 1, 10, 0, 0, time.FixedZone("EST", -5*3600)), 1),
		time.Date(2026, 11, 2, 1, 30, 0, 0, ny))
}

// @every is elapsed time: it runs straight through the repeated hour.
func TestNext_EveryIgnoresDST(t *testing.T) {
	from := time.Date(2026, 11, 1, 5, 0, 0, 0, time.UTC) // 01:00 EDT
	assertFires(t, fires(t, "@every 30m", from, 3),
		from.Add(30*time.Minute), from.Add(60*time.Minute), from.Add(90*time.Minute))
}

// A CRON_TZ prefix pins the zone whatever tz the schedule row carries.
func TestNext_CronTZPrefix(t *testing.T) {
	got, err := NewEvaluator().Next("CRON_TZ=America/New_York 30 2 * * *", "UTC", time.Date(2026, 3, 7, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2026, 3, 8, 3, 30, 0, 0, newYork(t)); !got.Equal(want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// The grammar is the daemon's: seconds, descriptors, ORed day fields, the
// Quartz specials. Never-firing expressions are rejected.
func TestValidate(t *testing.T) {
	for _, expr := range []string{"*/5 * * * *", "0 */10 * * * *", "@daily", "@every 1h30m", "0 0 L * *", "0 9 * * FRI#3", "0 0 1 * MON"} {
		if err := Validate(expr); err != nil {
			t.Errorf("Validate(%q) = %v, want nil", expr, err)
		}
	}
	for _, expr := range []string{"not a cron", "@manual", "@triggered", "0 0 30 2 *", "61 * * * *"} {
		if err := Validate(expr); !errors.Is(err, ErrInvalid) {
			t.Errorf("Validate(%q) = %v, want ErrInvalid", expr, err)
		}
	}
}

func TestWithinMinute(t *testing.T) {
	for expr, want := range map[string]bool{
		"": false, "* * * * *": false, "30 * * * * *": false, "@every 1m": false, "@hourly": false,
		"* * * * * *": true, "*/30 * * * * *": true, "0,30 5 * * * *": true, "@every 59s": true,
	} {
		if got := WithinMinute(expr); got != want {
			t.Errorf("WithinMinute(%q) = %v, want %v", expr, got, want)
		}
	}
}

func TestLoadZone(t *testing.T) {
	for tz, ok := range map[string]bool{"": true, "UTC": true, "Europe/Bratislava": true, "Local": false, "Nowhere": false} {
		if _, err := LoadZone(tz); (err == nil) != ok {
			t.Errorf("LoadZone(%q) = %v", tz, err)
		}
	}
}

// DowOrDom: a restricted day-of-month and day-of-week match on either.
func TestNext_DayFieldsORed(t *testing.T) {
	// 2026-06-01 is a Monday; "1st or any Monday" from 2026-06-02 is Mon 06-08.
	got, err := NewEvaluator().Next("0 0 1 * MON", "UTC", time.Date(2026, 6, 2, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2026, 6, 8, 0, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestNext_InvalidCron(t *testing.T) {
	e := NewEvaluator()
	_, err := e.Next("not a cron", "UTC", time.Now())
	if !errors.Is(err, ErrInvalid) {
		t.Errorf("expected ErrInvalid, got %v", err)
	}
}

func TestNext_InvalidTimezone(t *testing.T) {
	e := NewEvaluator()
	_, err := e.Next("0 * * * *", "Mars/Phobos", time.Now())
	if !errors.Is(err, ErrInvalidTimezone) {
		t.Errorf("expected ErrInvalidTimezone, got %v", err)
	}
}
