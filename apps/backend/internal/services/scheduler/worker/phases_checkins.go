package worker

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/runwisp/station-backend/internal/checkin"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
)

// maxDuePerCycle is how many overdue machines one pass takes: a whole
// check-in's, so a fleet that misses together is one alert.
const maxDuePerCycle = 1000

// missCheckIns marks the check-in machines whose expected ping didn't come in
// time as missed and moves each to its next expected ping. A first miss
// alerts, once per cause: one checkin.missed per check-in for all its machines
// that missed in this pass, or one checkin.machine_missed for a machine that
// stopped pinging altogether. After that a machine is quiet until it pings
// again. The deadlines are wake candidates (nextWake), so this runs when
// one passes. What the pass changes is one transaction, and its alerts go out
// after it: a pass cut short is repeated whole instead of losing them.
func (w *Worker) missCheckIns(ctx context.Context, orgID string, bundle OrgRepos, now time.Time) error {
	if bundle.CheckIns == nil {
		return nil
	}
	due, err := bundle.CheckIns.ListDueCheckInHosts(ctx, now, maxDuePerCycle)
	if err != nil {
		return fmt.Errorf("list due: %w", err)
	}
	if len(due) == 0 {
		return nil
	}
	names := map[string]bool{}
	for _, h := range due {
		names[h.CheckIn] = true
	}
	cs, err := bundle.CheckIns.CheckInsByName(ctx, slices.Collect(maps.Keys(names)))
	if err != nil {
		return fmt.Errorf("check-ins: %w", err)
	}
	byName := map[string]domain.CheckIn{}
	for _, c := range cs {
		byName[c.Name] = c
	}

	var alerts []msg.NotificationRaisedEvent
	err = bundle.CheckIns.RunInTx(ctx, func(tx CheckInRepo) error {
		alerts, err = w.advanceDue(ctx, orgID, tx, due, byName, now)
		return err
	})
	if err != nil {
		return err
	}
	for _, a := range alerts {
		w.terminalizer.Raise(context.WithoutCancel(ctx), a)
	}
	return nil
}

// advanceDue moves the due machines on and returns the alerts that calls for.
func (w *Worker) advanceDue(ctx context.Context, orgID string, tx CheckInRepo, due []domain.CheckInHost, byName map[string]domain.CheckIn, now time.Time) ([]msg.NotificationRaisedEvent, error) {
	missed := map[string][]domain.CheckInHost{} // by check-in, those that may need an alert
	machines := map[string]bool{}
	for _, h := range due {
		c, ok := byName[h.CheckIn]
		if !ok || h.ExpectedAt == nil {
			continue // deleted since the list
		}
		expected, next := checkin.Deadline(c, h.LastPingAt, now)
		// Nobody was there to take a ping while the station itself was down.
		miss := !w.wasDown(c, h, now)
		moved, err := tx.AdvanceCheckInHost(ctx, h, miss, expected, next)
		if err != nil {
			return nil, fmt.Errorf("advance %s/%s: %w", h.CheckIn, h.Host, err)
		}
		if !moved || !miss {
			continue
		}
		if h.Host != "" {
			machines[h.Host] = true
		}
		if !h.Alerted && !h.Down {
			missed[h.CheckIn] = append(missed[h.CheckIn], h)
		}
	}
	down, alerts, err := machinesDown(ctx, orgID, tx, slices.Sorted(maps.Keys(machines)), now)
	if err != nil {
		return nil, err
	}
	for _, name := range slices.Sorted(maps.Keys(missed)) {
		hosts := slices.DeleteFunc(missed[name], func(h domain.CheckInHost) bool { return down[h.CheckIn+"/"+h.Host] })
		if len(hosts) == 0 {
			continue
		}
		hostNames := make([]string, len(hosts))
		for i, h := range hosts {
			hostNames[i] = h.Host
		}
		if err := tx.MarkCheckInHostsAlerted(ctx, name, hostNames); err != nil {
			return nil, fmt.Errorf("mark %s alerted: %w", name, err)
		}
		alerts = append(alerts, msg.NotificationRaisedEvent{
			OrgID: orgID, Kind: string(domain.KindCheckInMissed), TaskName: name,
			Detail: missedDetail(byName[name], hosts), OccurredAt: now.UnixMilli(),
		})
	}
	return alerts, nil
}

// machinesDown returns the alerts for those of the machines that turn out to
// have stopped pinging, in place of the ones their check-ins raised so far,
// and the "check-in/machine" pairs they cover from now on.
func machinesDown(ctx context.Context, orgID string, tx CheckInRepo, machines []string, now time.Time) (covered map[string]bool, alerts []msg.NotificationRaisedEvent, err error) {
	covered = map[string]bool{}
	if len(machines) == 0 {
		return covered, nil, nil
	}
	rows, err := tx.MarkMachinesDown(ctx, machines)
	if err != nil {
		return nil, nil, fmt.Errorf("mark machines down: %w", err)
	}
	raised := map[string]bool{}
	for _, d := range rows {
		covered[d.CheckIn+"/"+d.Host] = true
		if d.HadAlert {
			_, _, left, err := tx.CountCheckInHosts(ctx, d.CheckIn)
			if err != nil {
				return nil, nil, fmt.Errorf("count %s: %w", d.CheckIn, err)
			}
			if left == 0 {
				if err := tx.ResolveNotifications(ctx, "", "", d.CheckIn, checkin.OwnAlerts, now); err != nil {
					return nil, nil, fmt.Errorf("resolve %s: %w", d.CheckIn, err)
				}
				// Its incidents end too: the machine's own is the one open now.
				alerts = append(alerts, msg.NotificationRaisedEvent{
					OrgID: orgID, Kind: string(domain.KindCheckInRecovered), TaskName: d.CheckIn,
					OccurredAt: now.UnixMilli(), Quiet: true,
				})
			}
		}
		if d.WasDown || raised[d.Host] {
			continue
		}
		raised[d.Host] = true
		// All of them go quiet with it, those not due yet included.
		names, err := tx.MachineCheckIns(ctx, d.Host)
		if err != nil {
			return nil, nil, fmt.Errorf("check-ins of %s: %w", d.Host, err)
		}
		alerts = append(alerts, msg.NotificationRaisedEvent{
			OrgID: orgID, Kind: string(domain.KindMachineMissed), TaskName: d.Host, CheckIns: names,
			Detail:     fmt.Sprintf("%d check-ins missed · last ping %s", d.Missed, d.LastPing.UTC().Format(missedTime)),
			OccurredAt: now.UnixMilli(),
		})
	}
	return covered, alerts, nil
}

// wasDown reports whether the station was down when h's overdue ping most
// likely came.
func (w *Worker) wasDown(c domain.CheckIn, h domain.CheckInHost, now time.Time) bool {
	if w.downtime == nil {
		return false
	}
	from, to := checkin.Window(c, h.LastPingAt, *h.ExpectedAt, *h.DueAt)
	down, up := w.downtime(now)
	return down.Before(to) && up.After(from)
}

const missedTime = "Mon 2 Jan 15:04 MST"

// missedDetail names the machines and when the ping was expected, as the
// alert's body: "No ping from web-7, web-12 · expected Mon 2 Jan 03:00 CET".
func missedDetail(c domain.CheckIn, hosts []domain.CheckInHost) string {
	names := make([]string, 0, len(hosts))
	for _, h := range hosts {
		if h.Host != "" {
			names = append(names, h.Host)
		}
	}
	const show = 5
	from := ""
	if len(names) > 0 {
		from = " from " + strings.Join(names[:min(len(names), show)], ", ")
		if len(names) > show {
			from += fmt.Sprintf(" and %d more", len(names)-show)
		}
	}
	at := hosts[0].ExpectedAt.UTC()
	if loc, err := time.LoadLocation(c.Timezone); err == nil {
		at = at.In(loc)
	}
	return "No ping" + from + " · expected " + at.Format(missedTime)
}
