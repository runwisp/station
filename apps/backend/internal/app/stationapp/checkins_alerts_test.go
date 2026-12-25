package stationapp

import (
	"slices"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/db/dbtest"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/services/api/checkinmgmt"
)

// alert puts an open alert in the inbox, as the delivery of kind would.
func (r *checkInRig) alert(kind domain.NotificationKind, subject string) {
	r.t.Helper()
	if _, err := r.db.Exec(`INSERT INTO notifications (org_id, id, fingerprint, kind, severity, title, task_name, created_at, last_occurred_at)
		VALUES ($1, $2, $2, $3, 'error', 't', $4, 0, 0)`, dbtest.OrgID, string(kind)+subject, string(kind), subject); err != nil {
		r.t.Fatal(err)
	}
}

// open checks which alerts are still open.
func (r *checkInRig) open(step string, want ...string) {
	r.t.Helper()
	rows, err := r.db.Query(`SELECT kind || ' ' || task_name FROM notifications WHERE resolved_at IS NULL ORDER BY 1`)
	if err != nil {
		r.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var got []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			r.t.Fatal(err)
		}
		got = append(got, s)
	}
	if !slices.Equal(got, want) {
		r.t.Fatalf("%s: open alerts %q, want %q", step, got, want)
	}
}

func (r *checkInRig) patch(name string, e checkinmgmt.Edit) {
	r.t.Helper()
	if _, err := r.svc.Patch(r.t.Context(), dbtest.OrgID, name, e); err != nil {
		r.t.Fatal(err)
	}
}

// The alert of a machine that only sent a test ends when the real one joins,
// or when a failed test drops off.
func TestCheckInTestAlertEnds(t *testing.T) {
	r := newCheckInRig(t, dec(1, 14, 0))
	r.set("backup", "0 3 * * *")
	r.ping("backup", "laptop", 0)
	r.to(dec(2, 4, 1))
	r.want("the laptop's test isn't followed by a run", "missed backup")
	r.to(dec(3, 3, 0))
	r.ping("backup", "web-1", 0)
	r.want("the server runs it", "recovered backup")
	r.to(dec(3, 10, 0))
	r.ping("backup", "laptop", 1)
	r.want("a failed test", "failed backup")
	for d := 4; d <= 10; d++ {
		r.to(dec(d, 3, 0))
		r.ping("backup", "web-1", 0)
	}
	r.want("the failed test is a week old at most")
	r.to(dec(11, 3, 0))
	r.ping("backup", "web-1", 0)
	r.want("the test dropped off", "recovered backup")
	r.to(dec(12, 4, 1))
	r.want("alerts still work", "missed backup")
	r.ping("backup", "web-1", 0)
	r.want("and end", "recovered backup")
}

// A machine alert ends once the machine is down on no check-in anymore,
// whatever cleared it.
func TestCheckInMachineAlertEnds(t *testing.T) {
	for name, end := range map[string]func(r *checkInRig, checkIn string){
		"disabled": func(r *checkInRig, c string) { on := true; r.patch(c, checkinmgmt.Edit{Disabled: &on}) },
		"deleted": func(r *checkInRig, c string) {
			if err := r.svc.Delete(r.t.Context(), dbtest.OrgID, c); err != nil {
				r.t.Fatal(err)
			}
		},
		"removed": func(r *checkInRig, c string) {
			if err := r.svc.RemoveMachines(r.t.Context(), dbtest.OrgID, c, []string{"db-1"}); err != nil {
				r.t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newCheckInRig(t, dec(1, 3, 0))
			r.set("backup", "0 3 * * *")
			r.set("logs", "0 3 * * *")
			r.ping("backup", "db-1", 2)
			r.ping("logs", "db-1", 0)
			r.want("failed", "failed backup")
			r.alert(domain.KindCheckInFailed, "backup")
			r.to(dec(2, 4, 1))
			r.want("down", "quiet recovered backup", "machine_missed db-1")
			r.open("the machine's alert replaces the failure's")
			r.alert(domain.KindMachineMissed, "db-1")
			end(r, "backup")
			r.open("still down on logs", "checkin.machine_missed db-1")
			r.want("nothing ended yet")
			end(r, "logs")
			r.open("down nowhere")
			r.want("the channels hear it too", "closed machine_recovered db-1")
			if got := r.notes.last.CheckIns; !slices.Contains(got, "logs") {
				t.Errorf("the all-clear is for rules about %q, want logs", got)
			}
		})
	}
}

// Whatever ends a check-in's own alert, the channels that got it hear so.
func TestCheckInAlertClosed(t *testing.T) {
	for name, end := range map[string]func(r *checkInRig) error{
		"schedule corrected": func(r *checkInRig) error { r.set("backup", "0 5 * * *"); return nil },
		"machine removed": func(r *checkInRig) error {
			return r.svc.RemoveMachines(r.t.Context(), dbtest.OrgID, "backup", []string{"db-1"})
		},
		"machine removed everywhere": func(r *checkInRig) error {
			return r.svc.RemoveMachines(r.t.Context(), dbtest.OrgID, "", []string{"db-1"})
		},
		"deleted": func(r *checkInRig) error { return r.svc.Delete(r.t.Context(), dbtest.OrgID, "backup") },
	} {
		t.Run(name, func(t *testing.T) {
			r := newCheckInRig(t, dec(1, 3, 0))
			r.set("backup", "0 3 * * *")
			r.ping("backup", "db-1", 0)
			r.to(dec(2, 4, 1))
			r.want("missed", "missed backup")
			if err := end(r); err != nil {
				t.Fatal(err)
			}
			r.want("closed", "closed recovered backup")
			r.set("backup", "0 6 * * *")
			r.want("once")
		})
	}
}

// A machine that stops pinging is news to rules about any of its check-ins,
// those whose ping isn't due yet included, and so is its return.
func TestCheckInMachineAlertNamesCheckIns(t *testing.T) {
	r := newCheckInRig(t, dec(1, 3, 0))
	for name, cron := range map[string]string{"backup": "0 3 * * *", "logs": "0 4 * * *", "sync": "0 4 * * *"} {
		r.set(name, cron)
	}
	r.ping("backup", "db-1", 0)
	r.to(dec(1, 4, 0))
	r.ping("logs", "db-1", 0)
	r.ping("sync", "db-1", 0)
	r.to(dec(2, 3, 0))
	r.ping("backup", "db-1", 0)
	r.to(dec(2, 5, 1))
	r.want("it stopped after the backup", "machine_missed db-1")
	all := []string{"backup", "logs", "sync"}
	if got := r.notes.last.CheckIns; !slices.Equal(got, all) {
		t.Errorf("down: check-ins %q, want %q", got, all)
	}
	r.ping("logs", "db-1", 0)
	r.want("back", "machine_recovered db-1")
	if got := r.notes.last.CheckIns; !slices.Equal(got, all) {
		t.Errorf("back: check-ins %q, want %q", got, all)
	}
}

// A pass that fails halfway leaves its alerts to the next one.
func TestCheckInPassFailsHalfway(t *testing.T) {
	r := newCheckInRig(t, dec(1, 3, 0))
	r.set("backup", "0 3 * * *")
	r.ping("backup", "web-1", 0)
	r.ping("backup", "web-2", 0)
	exec := func(q string) {
		t.Helper()
		if _, err := r.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	exec(`ALTER TABLE checkin_pings ADD CONSTRAINT halfway CHECK (host <> 'web-2') NOT VALID`)
	r.to(dec(2, 4, 2))
	r.want("nothing stored, nothing said")
	exec(`ALTER TABLE checkin_pings DROP CONSTRAINT halfway`)
	r.to(dec(2, 4, 3))
	r.want("the next pass", "missed backup")
}

// A restart hides a missed ping only around the time it would have come.
func TestCheckInMissedDespiteRestart(t *testing.T) {
	r := newCheckInRig(t, dec(1, 3, 0))
	r.set("backup", "0 3 * * *")
	r.ping("backup", "web-1", 0)
	r.down = [2]time.Time{dec(2, 3, 30), dec(2, 3, 31)}
	r.to(dec(2, 4, 1))
	r.want("it pings at 03:00, the restart was later", "missed backup")
	r.to(dec(3, 3, 20))
	r.ping("backup", "web-1", 0)
	r.want("back, after 20 minutes", "recovered backup")
	r.down = [2]time.Time{dec(4, 3, 30), dec(4, 3, 31)}
	r.to(dec(4, 4, 1))
	r.want("it may have pinged at 03:30")
}

// Allowing less delay than has already passed alerts now, not tomorrow.
func TestCheckInLessDelayAllowed(t *testing.T) {
	r := newCheckInRig(t, dec(1, 3, 0))
	r.set("backup", "0 3 * * *")
	r.ping("backup", "web-1", 0)
	r.to(dec(2, 3, 30))
	late := 10 * time.Minute
	r.patch("backup", checkinmgmt.Edit{Late: &late})
	r.to(dec(2, 3, 31))
	r.want("20 minutes too late", "missed backup")
	r.to(dec(2, 12, 0))
	r.want("once")
}
