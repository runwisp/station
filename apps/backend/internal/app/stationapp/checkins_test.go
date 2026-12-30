package stationapp

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/checkin"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/db/dbtest"
	orgrepo "github.com/runwisp/station-backend/internal/db/org/repo"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/cron"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/services/api/checkinmgmt"
	"github.com/runwisp/station-backend/internal/services/scheduler/orgrepos"
	"github.com/runwisp/station-backend/internal/services/scheduler/worker"
)

type oneDB struct{ db *sql.DB }

func (o oneDB) Open(context.Context, string) (core.OrgDB, func(), error) {
	return o.db, func() {}, nil
}

// raised keeps the notifications published, as "kind subject".
type raised struct {
	got  []string
	last msg.NotificationRaisedEvent
}

func (r *raised) Publish(_ context.Context, _ string, ev any) error {
	if n, ok := ev.(msg.NotificationRaisedEvent); ok {
		note := strings.TrimPrefix(n.Kind, "checkin.") + " " + n.TaskName
		if n.Quiet {
			note = "quiet " + note
		}
		if n.EndReason == checkin.Closed {
			note = "closed " + note
		}
		r.last = n
		r.got = append(r.got, note)
	}
	return nil
}

// idleClock ends the worker's Run once it would sleep.
type idleClock struct {
	*timex.FakeClock
	idle func()
}

func (c *idleClock) After(time.Duration) <-chan time.Time {
	c.idle()
	return nil
}

type checkInRig struct {
	t      *testing.T
	db     *sql.DB
	clock  *idleClock
	svc    *checkinmgmt.Service
	notes  *raised
	worker *worker.Worker
	key    string
	down   [2]time.Time
}

func newCheckInRig(t *testing.T, start time.Time) *checkInRig {
	r := &checkInRig{t: t, db: dbtest.Org(t), clock: &idleClock{FakeClock: timex.NewFakeAt(start)}, notes: &raised{}}
	wake := memstate.NewWakeIndex()
	r.svc = checkinmgmt.New(orgrepo.NewFor[checkinmgmt.Repo](oneDB{r.db}, nil), r.notes, wake, r.clock, nil)
	r.worker = worker.New(worker.Deps{
		Wake: wake, Concurrency: memstate.NewConcurrencyChecker(nil), Publisher: r.notes,
		Repos: orgrepos.New(orgrepos.Deps{Opener: oneDB{r.db}, Clock: r.clock}), Cron: cron.NewEvaluator(), Clock: r.clock,
		Downtime: func(time.Time) (time.Time, time.Time) { return r.down[0], r.down[1] },
	})
	k, err := r.svc.PingKey(t.Context(), dbtest.OrgID)
	if err != nil {
		t.Fatal(err)
	}
	r.key = k.Current
	return r
}

// to moves the clock to at, letting the scheduler act on every deadline that
// passes on the way.
func (r *checkInRig) to(at time.Time) {
	r.t.Helper()
	for r.clock.Now().Before(at) {
		r.clock.Set(r.clock.Now().Add(min(at.Sub(r.clock.Now()), time.Minute)))
		ctx, cancel := context.WithCancel(r.t.Context())
		r.clock.idle = cancel
		if err := r.worker.Run(ctx); err != nil {
			r.t.Fatal(err)
		}
		cancel()
	}
}

func (r *checkInRig) ping(name, host string, exit int) {
	r.t.Helper()
	if err := r.svc.Ping(r.t.Context(), checkinmgmt.PingInput{Key: r.key, Name: name, Host: host, ExitCode: exit}); err != nil {
		r.t.Fatal(err)
	}
}

func (r *checkInRig) set(name, cron string) {
	r.t.Helper()
	if _, err := r.svc.Put(r.t.Context(), dbtest.OrgID, name, checkinmgmt.Settings{Cron: cron}); err != nil {
		r.t.Fatal(err)
	}
}

func (r *checkInRig) list(f domain.CheckInFilter) checkinmgmt.List {
	r.t.Helper()
	l, err := r.svc.List(r.t.Context(), dbtest.OrgID, f, nil, 50)
	if err != nil {
		r.t.Fatal(err)
	}
	return l
}

func (r *checkInRig) state(name string) domain.CheckInState {
	r.t.Helper()
	d, err := r.svc.Get(r.t.Context(), dbtest.OrgID, name, "")
	if err != nil {
		r.t.Fatal(err)
	}
	return d.State
}

// want checks the notifications raised since the last call.
func (r *checkInRig) want(step string, notes ...string) {
	r.t.Helper()
	got := r.notes.got
	r.notes.got = nil
	if !slices.Equal(got, notes) {
		r.t.Fatalf("%s: notified %q, want %q", step, got, notes)
	}
}

func dec(day, hour, minute int) time.Time {
	return time.Date(2026, 12, day, hour, minute, 0, 0, time.UTC)
}

// Setting up, testing by hand and forgetting to save the crontab: the test
// isn't a run, and the first scheduled time that brings nothing alerts.
func TestCheckInTestIsNotARun(t *testing.T) {
	r := newCheckInRig(t, dec(1, 14, 0))
	r.set("backup", "0 3 * * *")
	if s := r.state("backup"); s != domain.CheckInWaiting {
		t.Fatalf("state = %s", s)
	}
	r.ping("backup", "web-1", 0)
	r.to(dec(1, 14, 5))
	r.ping("backup", "web-1", 0)
	if s := r.state("backup"); s != domain.CheckInConnected {
		t.Fatalf("after tests: %s", s)
	}
	r.to(dec(2, 3, 59))
	r.want("nothing yet")
	r.to(dec(2, 4, 1))
	r.want("never saved", "missed backup")
	r.to(dec(3, 5, 0))
	r.want("still missing stays quiet")
	r.to(dec(4, 3, 0))
	r.ping("backup", "web-1", 0)
	r.want("runs", "recovered backup")
	if s := r.state("backup"); s != domain.CheckInOK {
		t.Fatalf("after a run: %s", s)
	}
	// A test from another machine doesn't make it expected.
	r.to(dec(4, 10, 0))
	r.ping("backup", "laptop", 0)
	r.to(dec(5, 3, 0))
	r.ping("backup", "web-1", 0)
	r.to(dec(5, 12, 0))
	r.want("laptop isn't missed")
	r.to(dec(12, 3, 0))
	r.want("web-1 is", "missed backup")
	r.ping("backup", "web-1", 0)
	r.want("", "recovered backup")
	if l := r.list(domain.CheckInFilter{Machine: "laptop"}); len(l.Rows) != 0 {
		t.Fatalf("laptop is still listed: %+v", l.Rows)
	}
}

func TestCheckInFailureAndLateRun(t *testing.T) {
	r := newCheckInRig(t, dec(1, 3, 0))
	r.set("backup", "0 3 * * *")
	r.ping("backup", "", 0)
	r.to(dec(2, 3, 0))
	r.ping("backup", "", 2)
	r.to(dec(2, 9, 0))
	r.ping("backup", "", 2)
	r.want("one alert per failure", "failed backup")
	r.to(dec(2, 10, 0))
	r.ping("backup", "", 0)
	r.want("a fix run by hand counts", "recovered backup")
	r.to(dec(3, 5, 10))
	r.want("late", "missed backup")
	r.ping("backup", "", 0)
	r.want("came after all", "recovered backup")
	d, err := r.svc.Get(t.Context(), dbtest.OrgID, "backup", "")
	if err != nil {
		t.Fatal(err)
	}
	if h := d.Hosts[0]; h.LastLate != 130*time.Minute || d.Strips[0].Cells[29] != checkinmgmt.CellLate || d.Strips[0].Cells[28] != checkinmgmt.CellFailed {
		t.Fatalf("late run: %+v %v", h, d.Strips[0].Cells)
	}
	late := 3 * time.Hour
	if _, err := r.svc.Patch(t.Context(), dbtest.OrgID, "backup", checkinmgmt.Edit{Late: &late}); err != nil {
		t.Fatal(err)
	}
	r.to(dec(4, 5, 10))
	r.ping("backup", "", 0)
	r.want("allowed now")
	ps, err := r.svc.Pings(t.Context(), dbtest.OrgID, "backup", domain.CheckInPingFilter{}, 10)
	if err != nil || len(ps) != 6 {
		t.Fatalf("pings = %+v, %v", ps, err)
	}
	for _, p := range ps {
		if p.ExitCode == nil {
			t.Fatalf("the missed ping stayed: %+v", p)
		}
	}
}

// One cause, one alert: machines missing the same check-in, and a machine
// missing several check-ins.
func TestCheckInMachinesDown(t *testing.T) {
	r := newCheckInRig(t, dec(1, 3, 0))
	jobs := []string{"backup", "logs", "prune"}
	r.set("backup", "0 3 * * *")
	r.set("logs", "0 6 * * *")
	r.set("prune", "0 9 * * *")
	run := func(day int, hosts ...string) {
		for i, j := range jobs {
			r.to(dec(day, 3*(i+1), 0))
			for _, h := range hosts {
				r.ping(j, h, 0)
			}
		}
	}
	run(1, "db-1", "db-2", "db-3", "db-4")
	r.want("all fine")
	r.to(dec(2, 3, 0))
	r.ping("backup", "db-1", 0)
	r.ping("backup", "db-2", 0)
	r.to(dec(2, 5, 0))
	r.want("two machines, one check-in", "missed backup")
	r.to(dec(2, 6, 0))
	for _, h := range []string{"db-1", "db-2", "db-3"} {
		r.ping("logs", h, 0)
	}
	r.to(dec(2, 8, 0))
	r.want("db-4 missed its second", "machine_missed db-4")
	l := r.list(domain.CheckInFilter{})
	if l.DownTotal != 1 || l.Down[0].Host != "db-4" || l.Down[0].Missed != 2 || l.Down[0].Of != 3 {
		t.Fatalf("down = %+v", l.Down)
	}
	if b := l.Rows[0]; b.Name != "backup" || b.Missed != 1 || !slices.Equal(b.Trouble, []string{"db-3"}) || b.Down != 1 {
		t.Fatalf("backup = %+v", b)
	}
	if g := l.Rows[1]; g.State != domain.CheckInOK {
		t.Fatalf("a down machine marks %+v", g)
	}
	r.to(dec(2, 9, 0))
	for _, h := range []string{"db-1", "db-2", "db-3"} {
		r.ping("prune", h, 0)
	}
	r.to(dec(2, 12, 0))
	r.want("its other misses are covered")
	run(3, "db-1", "db-2", "db-3", "db-4")
	r.want("db-4 is back", "recovered backup", "machine_recovered db-4")
	if l := r.list(domain.CheckInFilter{}); l.DownTotal != 0 || l.Rows[0].State != domain.CheckInOK {
		t.Fatalf("after: %+v", l)
	}
	if err := r.svc.RemoveMachines(t.Context(), dbtest.OrgID, "", []string{"db-4"}); err != nil {
		t.Fatal(err)
	}
	run(4, "db-1", "db-2", "db-3")
	r.to(dec(4, 12, 0))
	r.want("a removed machine isn't missed")
}

func TestCheckInStationDownDisabledRotated(t *testing.T) {
	r := newCheckInRig(t, dec(1, 3, 0))
	r.set("backup", "0 3 * * *")
	r.ping("backup", "web-1", 0)
	r.down = [2]time.Time{dec(2, 2, 0), dec(2, 3, 30)}
	r.to(dec(2, 12, 0))
	r.want("the station was down")
	if s := r.state("backup"); s != domain.CheckInOK {
		t.Fatalf("state = %s", s)
	}
	off, on := true, false
	if _, err := r.svc.Patch(t.Context(), dbtest.OrgID, "backup", checkinmgmt.Edit{Disabled: &off}); err != nil {
		t.Fatal(err)
	}
	r.to(dec(4, 12, 0))
	r.ping("backup", "web-1", 1)
	r.want("disabled")
	if s := r.state("backup"); s != domain.CheckInDisabled {
		t.Fatalf("state = %s", s)
	}
	if _, err := r.svc.Patch(t.Context(), dbtest.OrgID, "backup", checkinmgmt.Edit{Disabled: &on}); err != nil {
		t.Fatal(err)
	}
	r.to(dec(5, 4, 1))
	r.want("enabled", "missed backup")

	old := r.key
	k, err := r.svc.RotatePingKey(t.Context(), dbtest.OrgID)
	if err != nil {
		t.Fatal(err)
	}
	if l := r.list(domain.CheckInFilter{OldKey: true}); len(l.Rows) != 1 || l.OldKeyMachines != 1 {
		t.Fatalf("old key: %+v", l)
	}
	r.ping("backup", "web-1", 0) // the old key still works
	r.key = k.Current
	r.ping("backup", "web-1", 0)
	if l := r.list(domain.CheckInFilter{OldKey: true}); len(l.Rows) != 0 || l.OldKeyMachines != 0 {
		t.Fatalf("moved over: %+v", l)
	}
	r.clock.Set(dec(20, 0, 0))
	for _, key := range []string{old, "rwping_x_y", "", k.Current + "x"} {
		if err := r.svc.Ping(t.Context(), checkinmgmt.PingInput{Key: key, Name: "backup"}); err == nil {
			t.Errorf("key %q still pings", key)
		}
	}
}

// Setting a schedule on a check-in that already pings keeps every machine
// whose pings match it.
func TestCheckInScheduleSetLater(t *testing.T) {
	r := newCheckInRig(t, dec(1, 12, 10))
	for i := range 3 {
		r.ping("ship", fmt.Sprintf("web-%d", i+1), 0)
	}
	if s := r.state("ship"); s != domain.CheckInNoSchedule {
		t.Fatalf("state = %s", s)
	}
	r.to(dec(1, 12, 40))
	if err := r.svc.Create(t.Context(), dbtest.OrgID, []checkinmgmt.NewCheckIn{
		{Name: "ship", Settings: checkinmgmt.Settings{Cron: "10 * * * *"}}, {Name: "new-one", Settings: checkinmgmt.Settings{Cron: "@every 2h0m0s"}},
	}); err != nil {
		t.Fatal(err)
	}
	r.to(dec(1, 13, 10))
	r.ping("ship", "web-1", 0)
	r.to(dec(1, 13, 20))
	r.want("the two others", "missed ship")
	if s := r.state("new-one"); s != domain.CheckInWaiting {
		t.Fatalf("state = %s", s)
	}
}

// A check-in answers to its name in any case, as its pings do.
func TestCheckInNamesInAnyCase(t *testing.T) {
	r := newCheckInRig(t, dec(1, 12, 0))
	ctx := t.Context()
	r.set("Backup-DB", "0 3 * * *")
	r.ping("Backup-DB", "Web-1", 0)
	if d, err := r.svc.Get(ctx, dbtest.OrgID, "Backup-DB", "Web-1"); err != nil || d.Name != "backup-db" {
		t.Fatalf("get: %+v, %v", d.Name, err)
	}
	if ps, err := r.svc.Pings(ctx, dbtest.OrgID, "Backup-DB", domain.CheckInPingFilter{Host: "Web-1"}, 10); err != nil || len(ps) != 1 {
		t.Fatalf("pings: %v, %v", ps, err)
	}
	if l := r.list(domain.CheckInFilter{Machine: "Web-1", Names: []string{"Backup-DB"}}); len(l.Rows) != 1 {
		t.Fatalf("list: %+v", l.Rows)
	}
	if _, err := r.svc.Patch(ctx, dbtest.OrgID, "Backup-DB", checkinmgmt.Edit{Cron: new("0 4 * * *")}); err != nil {
		t.Fatalf("patch: %v", err)
	}
	if err := r.svc.RemoveMachines(ctx, dbtest.OrgID, "Backup-DB", []string{"Web-1"}); err != nil {
		t.Fatalf("remove machine: %v", err)
	}
	if err := r.svc.Delete(ctx, dbtest.OrgID, "Backup-DB"); err != nil {
		t.Fatalf("delete: %v", err)
	}
}

func TestCheckInRefused(t *testing.T) {
	r := newCheckInRig(t, dec(1, 12, 0))
	for what, in := range map[string][]checkinmgmt.NewCheckIn{
		"twice in different case": {{Name: "a"}, {Name: "A"}},
		"every second":            {{Name: "a", Settings: checkinmgmt.Settings{Cron: "* * * * * *"}}},
		"every 30 seconds":        {{Name: "a", Settings: checkinmgmt.Settings{Cron: "@every 30s"}}},
		"the station's own zone":  {{Name: "a", Settings: checkinmgmt.Settings{Cron: "0 3 * * *", Timezone: "Local"}}},
	} {
		if err := r.svc.Create(t.Context(), dbtest.OrgID, in); !errors.Is(err, checkinmgmt.ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", what, err)
		}
	}
}

// The list is ranked in SQL and shown with states from Go: they must agree on
// every combination, and paging must not lose or repeat a row.
func TestCheckInListRanks(t *testing.T) {
	r := newCheckInRig(t, dec(10, 12, 0))
	now := r.clock.Now().UnixMilli()
	n := 0
	for _, c := range []struct{ cron, disabled string }{{"", "false"}, {"0 3 * * *", "false"}, {"0 3 * * *", "true"}} {
		for mask := range 1 << 7 {
			name := fmt.Sprintf("c%03d", n)
			n++
			if _, err := r.db.Exec(`INSERT INTO checkins (org_id, name, cron, disabled, created_at, updated_at) VALUES ($1, $2, $3, $4::boolean, 0, 0)`, dbtest.OrgID, name, c.cron, c.disabled); err != nil {
				t.Fatal(err)
			}
			// Machine kinds: ok, late, due, missed, failed, down, test.
			for i, h := range []struct {
				exit, expected, due, missed int64
				down, joined                bool
			}{
				{0, 60e3, 90e3, 0, false, true}, {0, -60e3, 60e3, 0, false, true}, {0, -90e3, -60e3, 0, false, true},
				{0, 60e3, 90e3, -60e3, false, true}, {3, 60e3, 90e3, 0, false, true}, {0, 60e3, 90e3, -60e3, true, true},
				{0, 0, 0, 0, false, false},
			} {
				if mask&(1<<i) == 0 {
					continue
				}
				at := func(d int64) any {
					if d == 0 {
						return nil
					}
					return now + d
				}
				if _, err := r.db.Exec(`INSERT INTO checkin_hosts (org_id, checkin, host, first_ping_at, last_ping_at, last_exit_code, expected_at, due_at, missed_at, down, joined)
					VALUES ($1, $2, $3, 0, 0, $4, $5, $6, $7, $8, $9)`,
					dbtest.OrgID, name, fmt.Sprintf("h%d", i), h.exit, at(h.expected), at(h.due), at(h.missed), h.down, h.joined); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	var after *domain.CheckInRow
	seen := map[string]bool{}
	for {
		l, err := r.svc.List(t.Context(), dbtest.OrgID, domain.CheckInFilter{}, after, 50)
		if err != nil {
			t.Fatal(err)
		}
		if l.Total != n {
			t.Fatalf("total = %d, want %d", l.Total, n)
		}
		last := -1
		for _, row := range l.Rows {
			if seen[row.Name] {
				t.Fatalf("%s twice", row.Name)
			}
			seen[row.Name] = true
			if rank := checkin.Rank(row.State); rank < last {
				t.Fatalf("%s is %s after rank %d", row.Name, row.State, last)
			} else {
				last = rank
			}
		}
		if l.Next == nil {
			break
		}
		if got := checkin.Rank(l.Rows[len(l.Rows)-1].State); got != l.Next.Rank {
			t.Fatalf("SQL rank %d, state's %d for %s", l.Next.Rank, got, l.Next.Name)
		}
		after = l.Next
	}
	if len(seen) != n {
		t.Fatalf("paged %d of %d", len(seen), n)
	}
	if l := r.list(domain.CheckInFilter{Q: "h4", Names: []string{"c016", "c001"}}); len(l.Rows) != 1 || l.Rows[0].Name != "c016" || !slices.Equal(l.Matches, []string{"h4"}) {
		t.Fatalf("search = %+v", l)
	}
}
