package cron

import (
	"time"

	gocron "github.com/netresearch/go-cron"
)

// nextOnWallClock evaluates spec on loc's wall clock and maps the match back
// to an instant, which gives both DST rules in one place.
//
// The spec runs on a zone-less copy of the wall clock (UTC-labelled times),
// where no hour is skipped or repeated, so every wall time it names is found
// exactly once. firstInstant then maps each match to the earliest instant
// that reads it in loc, or for a skipped time to that time shifted forward by
// the gap. That mapping never goes backwards, so the first match landing after
// `after` is the next fire. A match whose first reading already passed (the
// repeat of a fall-back hour) is stepped over: that is the dedup, decided from
// the date alone, no record of earlier firings needed.
func nextOnWallClock(spec *gocron.SpecSchedule, loc *time.Location, after time.Time) time.Time {
	wall, loc := onWall(spec, loc)
	for w := wallStart(after.In(loc)); ; {
		if w = wall.Next(w); w.IsZero() {
			return w
		}
		if t := firstInstant(w, loc); t.After(after) {
			return t
		}
	}
}

// onWall is spec on the zone-less wall clock, and the zone that clock belongs
// to: loc unless a CRON_TZ= prefix pins another.
func onWall(spec *gocron.SpecSchedule, loc *time.Location) (gocron.SpecSchedule, *time.Location) {
	wall := *spec
	if wall.Location != time.Local {
		loc = wall.Location
	}
	wall.Location = time.UTC
	return wall, loc
}

// skippedAt returns when the clocks jumped forward past the wall time that
// fire, one of spec's, stands in for; false when it wasn't skipped.
func skippedAt(spec *gocron.SpecSchedule, loc *time.Location, fire time.Time) (time.Time, bool) {
	wall, loc := onWall(spec, loc)
	fire = fire.In(loc)
	jump, _ := fire.ZoneBounds()
	if jump.IsZero() {
		return time.Time{}, false
	}
	_, now := fire.Zone()
	_, before := jump.Add(-time.Second).Zone()
	gap := time.Duration(now-before) * time.Second
	if gap <= 0 || fire.Sub(jump) >= gap {
		return time.Time{}, false
	}
	names := func(w time.Time) bool { return wall.Next(w.Add(-time.Second)).Equal(w) }
	w := asWall(fire)
	return jump, names(w.Add(-gap)) && !names(w)
}

// wallStart is where the wall-clock search for a fire after t begins: t's
// own wall time, except just after a spring-forward. There a gap time (02:30
// in a 02:00→03:00 gap) fires at 03:30, after a t of 03:10 that reads later
// on the wall, so the search starts from t read under the pre-gap offset
// (02:10) to still find it. Matches this exposes that fire before t are
// stepped over by the caller.
func wallStart(t time.Time) time.Time {
	w := asWall(t)
	start, _ := t.ZoneBounds()
	if start.IsZero() {
		return w
	}
	_, now := t.Zone()
	_, before := start.Add(-time.Second).Zone()
	if gap := time.Duration(now-before) * time.Second; gap > 0 && t.Sub(start) < gap {
		return w.Add(-gap)
	}
	return w
}

// firstInstant is the earliest instant whose wall clock in loc reads w. A
// wall time inside a spring-forward gap has none; it is read under the offset
// from before the gap instead, which puts it the same distance past the gap's
// end as w is past its start (02:30 in a 02:00->03:00 gap -> 03:30).
// time.Date can't be used for either case: its pick between two readings, and
// where it puts a skipped time, are unspecified.
func firstInstant(w time.Time, loc *time.Location) time.Time {
	// Read w under the offsets in force half a day either side of it; zones
	// don't change twice within a day, so those are the only candidates.
	u := w.Unix()
	_, before := time.Unix(u-12*3600, 0).In(loc).Zone()
	_, after := time.Unix(u+12*3600, 0).In(loc).Zone()
	early, late := time.Unix(u-int64(before), 0).In(loc), time.Unix(u-int64(after), 0).In(loc)
	if early.After(late) {
		early, late = late, early
	}
	switch {
	case asWall(early).Equal(w):
		return early
	case asWall(late).Equal(w):
		return late
	default: // in a gap
		return time.Unix(u-int64(before), 0).In(loc)
	}
}

// asWall drops t's zone, keeping the wall-clock reading: 01:30 EDT and 01:30
// EST both become 01:30 UTC.
func asWall(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), time.UTC)
}
