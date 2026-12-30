package checkinmgmt

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/runwisp/station-backend/internal/checkin"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/cron"
	"github.com/runwisp/station-backend/internal/platform/ptr"
)

// maxLate bounds a delay set by hand.
const maxLate = 7 * 24 * time.Hour

// Settings is a check-in's editable part.
type Settings struct {
	// Cron "" expects nothing: only failures alert. Timezone "" is UTC.
	Cron     string
	Timezone string
	// Late 0 is auto.
	Late     time.Duration
	Disabled bool
}

// Edit changes the settings that are set.
type Edit struct {
	Cron, Timezone *string
	Late           *time.Duration
	Disabled       *bool
}

func (in *Settings) validate() error {
	in.Cron = strings.TrimSpace(in.Cron)
	if in.Cron == "" {
		in.Timezone = ""
	} else if err := cron.Validate(in.Cron); err != nil {
		return fmt.Errorf("%w: schedule: %w", ErrInvalid, err)
	}
	if cron.WithinMinute(in.Cron) {
		return fmt.Errorf("%w: a ping can be expected once a minute at most", ErrInvalid)
	}
	if _, err := cron.LoadZone(in.Timezone); err != nil {
		return fmt.Errorf("%w: unknown time zone %q", ErrInvalid, in.Timezone)
	}
	if in.Late < 0 || in.Late > maxLate {
		return fmt.Errorf("%w: a ping can be at most 7 days late", ErrInvalid)
	}
	return nil
}

func (in Settings) of(name string) domain.CheckIn {
	return domain.CheckIn{Name: name, Cron: in.Cron, Timezone: in.Timezone, Late: in.Late, Disabled: in.Disabled}
}

// create stores a new check-in within the org's limit.
func create(ctx context.Context, tx Repo, c domain.CheckIn, now time.Time) error {
	n, err := tx.CountCheckIns(ctx)
	if err != nil {
		return err
	}
	if n >= maxCheckIns {
		return fmt.Errorf("%w: at most %d per organization", ErrLimit, maxCheckIns)
	}
	_, err = tx.CreateCheckIn(ctx, c, now)
	return err
}

// change stores c's new settings and what they mean for its machines, and
// returns the soonest deadline and the all-clears of the alerts that ends. A
// new schedule, like enabling, starts from now: nothing it would have expected
// before counts.
func change(ctx context.Context, tx Repo, prev, c domain.CheckIn, now time.Time) (*time.Time, []msg.NotificationRaisedEvent, error) {
	c.CreatedAt, c.UpdatedAt = prev.CreatedAt, prev.UpdatedAt
	if c == prev {
		return nil, nil, nil
	}
	down, err := downMachines(ctx, tx, c.Name)
	if err != nil {
		return nil, nil, err
	}
	if err := tx.UpdateCheckIn(ctx, c, now); err != nil {
		return nil, nil, err
	}
	hosts, err := tx.CheckInHosts(ctx, []string{c.Name})
	if err != nil {
		return nil, nil, err
	}
	fresh := c.Cron != prev.Cron || c.Timezone != prev.Timezone || c.Disabled != prev.Disabled
	joined := false
	for i, h := range hosts {
		hosts[i].Joined = checkin.Rejoin(c, h, now)
		joined = joined || hosts[i].Joined
	}
	var soonest *time.Time
	wasAlerted, alerted := false, false
	for _, h := range hosts {
		wasAlerted = wasAlerted || h.Alerted
		last := h.LastPingAt
		if fresh {
			last = now
			h.MissedAt, h.LastMissedAt, h.Down, h.LastLate = nil, nil, false, 0
			h.Alerted = h.Alerted && h.LastExitCode != 0 && !c.Disabled
		}
		if h.LastLate <= checkin.AllowedLate(c, now) {
			h.LastLate = 0
		}
		waiting := h.ExpectedAt
		h.ExpectedAt, h.DueAt = nil, nil
		if h.Joined || !joined {
			h.ExpectedAt, h.DueAt = checkin.Deadline(c, last, now)
		}
		if !fresh && waiting != nil && h.ExpectedAt != nil && h.ExpectedAt.After(*waiting) {
			// With less delay allowed, the ping it waits for is too late already.
			h.ExpectedAt, h.DueAt = waiting, &now
		}
		alerted = alerted || h.Alerted
		if h.DueAt != nil && (soonest == nil || h.DueAt.Before(*soonest)) {
			soonest = h.DueAt
		}
		if err := tx.SaveCheckInHost(ctx, h); err != nil {
			return nil, nil, err
		}
	}
	var closed []msg.NotificationRaisedEvent
	if wasAlerted && !alerted {
		ev, err := closeCheckIn(ctx, tx, c.Name, "Its settings changed", now)
		if err != nil {
			return nil, nil, err
		}
		closed = append(closed, ev)
	}
	machines, err := closeMachines(ctx, tx, down, "Check-in "+c.Name+" changed", now)
	return soonest, append(closed, machines...), err
}

// closeCheckIn resolves the alerts of a check-in that no ping will end and
// returns the all-clear to raise once that is stored.
func closeCheckIn(ctx context.Context, tx Repo, name, why string, now time.Time) (msg.NotificationRaisedEvent, error) {
	return msg.NotificationRaisedEvent{
		Kind: string(domain.KindCheckInRecovered), TaskName: name, EndReason: checkin.Closed, Detail: why,
	}, tx.ResolveNotifications(ctx, "", "", name, checkin.OwnAlerts, now)
}

// downMachines returns the machines that are down on a check-in, "" for any,
// with the check-ins that expect each. Read before a change, closeMachines
// after it.
func downMachines(ctx context.Context, tx Repo, name string) (map[string][]string, error) {
	hosts, err := tx.DownHosts(ctx, name)
	if err != nil {
		return nil, err
	}
	down := make(map[string][]string, len(hosts))
	for _, h := range hosts {
		if down[h], err = tx.MachineCheckIns(ctx, h); err != nil {
			return nil, err
		}
	}
	return down, nil
}

// closeMachines is closeCheckIn for those of the down machines that aren't
// down on any check-in anymore.
func closeMachines(ctx context.Context, tx Repo, down map[string][]string, why string, now time.Time) ([]msg.NotificationRaisedEvent, error) {
	if len(down) == 0 {
		return nil, nil
	}
	still, err := tx.DownHosts(ctx, "")
	if err != nil {
		return nil, err
	}
	var closed []msg.NotificationRaisedEvent
	for _, h := range slices.Sorted(maps.Keys(down)) {
		if slices.Contains(still, h) {
			continue
		}
		if err := tx.ResolveNotifications(ctx, "", "", h, []string{string(domain.KindMachineMissed)}, now); err != nil {
			return nil, err
		}
		closed = append(closed, msg.NotificationRaisedEvent{
			Kind: string(domain.KindMachineRecovered), TaskName: h, CheckIns: down[h], EndReason: checkin.Closed, Detail: why,
		})
	}
	return closed, nil
}

// NewCheckIn is a check-in to set up.
type NewCheckIn struct {
	Name string
	Settings
}

// Create sets check-ins up ahead of their first ping. One that exists keeps
// its settings, and takes the schedule only when it has none.
func (s *Service) Create(ctx context.Context, orgID string, in []NewCheckIn) error {
	cs := make([]domain.CheckIn, 0, len(in))
	for _, n := range in {
		name, err := NormalizeName(n.Name)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(cs, func(c domain.CheckIn) bool { return c.Name == name }) {
			return fmt.Errorf("%w: %s is listed twice", ErrInvalid, name)
		}
		if err := n.validate(); err != nil {
			return err
		}
		cs = append(cs, n.of(name))
	}
	now := s.clock.Now()
	var (
		soonest *time.Time
		created []string
		closed  []msg.NotificationRaisedEvent
	)
	err := s.withRepo(ctx, orgID, func(repo Repo) error {
		return repo.RunInTx(ctx, func(tx Repo) error {
			soonest, created, closed = nil, nil, nil
			for _, c := range cs {
				prev, err := tx.GetCheckIn(ctx, c.Name)
				if errors.Is(err, core.ErrNotFound) {
					if err = create(ctx, tx, c, now); err == nil {
						created = append(created, c.Name)
					}
				} else if err == nil && prev.Cron == "" && c.Cron != "" {
					next := prev
					next.Cron, next.Timezone = c.Cron, c.Timezone
					var due *time.Time
					var evs []msg.NotificationRaisedEvent
					if due, evs, err = change(ctx, tx, prev, next, now); due != nil && (soonest == nil || due.Before(*soonest)) {
						soonest = due
					}
					closed = append(closed, evs...)
				}
				if err != nil {
					return err
				}
			}
			return nil
		})
	})
	if err != nil {
		return err
	}
	s.wakeAt(orgID, soonest)
	s.raise(ctx, orgID, closed...)
	for _, name := range created {
		s.record(ctx, orgID, "check_in.create", name)
	}
	return nil
}

// Put creates the check-in or replaces its settings (infrastructure as code
// declares check-ins this way).
func (s *Service) Put(ctx context.Context, orgID, name string, in Settings) (Row, error) {
	name, err := NormalizeName(name)
	if err != nil {
		return Row{}, err
	}
	return s.save(ctx, orgID, name, true, func(*Settings) *Settings { return &in })
}

// Patch changes some of a check-in's settings.
func (s *Service) Patch(ctx context.Context, orgID, name string, in Edit) (Row, error) {
	return s.save(ctx, orgID, fold(name), false, func(cur *Settings) *Settings {
		ptr.Set(&cur.Cron, in.Cron)
		ptr.Set(&cur.Timezone, in.Timezone)
		ptr.Set(&cur.Late, in.Late)
		ptr.Set(&cur.Disabled, in.Disabled)
		return cur
	})
}

func (s *Service) save(ctx context.Context, orgID, name string, upsert bool, edit func(*Settings) *Settings) (Row, error) {
	var (
		out     Row
		soonest *time.Time
		closed  []msg.NotificationRaisedEvent
		action  string
	)
	now := s.clock.Now()
	err := s.withRepo(ctx, orgID, func(repo Repo) error {
		return repo.RunInTx(ctx, func(tx Repo) error {
			prev, err := tx.GetCheckIn(ctx, name)
			missing := errors.Is(err, core.ErrNotFound)
			if err != nil && (!missing || !upsert) {
				return core.NotFoundAs(err, ErrNotFound)
			}
			set := edit(&Settings{Cron: prev.Cron, Timezone: prev.Timezone, Late: prev.Late, Disabled: prev.Disabled})
			if err := set.validate(); err != nil {
				return err
			}
			action, soonest, closed = "check_in.update", nil, nil
			if missing {
				action = "check_in.create"
				err = create(ctx, tx, set.of(name), now)
			} else {
				soonest, closed, err = change(ctx, tx, prev, set.of(name), now)
			}
			if err != nil {
				return err
			}
			rs, err := rows(ctx, tx, []domain.CheckInRow{{Name: name}}, "", now)
			if err == nil && len(rs) == 1 {
				out = rs[0]
			}
			return err
		})
	})
	if err != nil {
		return Row{}, err
	}
	s.wakeAt(orgID, soonest)
	s.raise(ctx, orgID, closed...)
	s.record(ctx, orgID, action, name)
	return out, nil
}

// Delete removes a check-in with its machines and pings. A machine that
// pings it again creates it anew.
func (s *Service) Delete(ctx context.Context, orgID, name string) error {
	name = fold(name)
	now := s.clock.Now()
	var closed []msg.NotificationRaisedEvent
	err := s.withRepo(ctx, orgID, func(repo Repo) error {
		return repo.RunInTx(ctx, func(tx Repo) error {
			closed = nil
			down, err := downMachines(ctx, tx, name)
			if err != nil {
				return err
			}
			_, _, alerted, err := tx.CountCheckInHosts(ctx, name)
			if err != nil {
				return err
			}
			ok, err := tx.DeleteCheckIn(ctx, name)
			if err != nil {
				return err
			}
			if !ok {
				return ErrNotFound
			}
			ev, err := closeCheckIn(ctx, tx, name, "The check-in was deleted", now)
			if err != nil {
				return err
			}
			if alerted > 0 {
				closed = append(closed, ev)
			}
			machines, err := closeMachines(ctx, tx, down, "Check-in "+name+" was deleted", now)
			closed = append(closed, machines...)
			return err
		})
	})
	if err == nil {
		s.raise(ctx, orgID, closed...)
		s.record(ctx, orgID, "check_in.delete", name)
	}
	return err
}

// RemoveMachines stops expecting pings from machines, on one check-in or, with
// name "", on every one. Their history stays, and a machine that pings again
// is back.
func (s *Service) RemoveMachines(ctx context.Context, orgID, name string, hosts []string) error {
	name, hosts = fold(name), foldAll(hosts)
	now := s.clock.Now()
	var closed []msg.NotificationRaisedEvent
	err := s.withRepo(ctx, orgID, func(repo Repo) error {
		return repo.RunInTx(ctx, func(tx Repo) error {
			closed = nil
			down, err := downMachines(ctx, tx, name)
			if err != nil {
				return err
			}
			alerted, err := tx.AlertedCheckIns(ctx, name, hosts)
			if err != nil {
				return err
			}
			n, err := tx.RemoveCheckInHosts(ctx, name, hosts)
			if err != nil {
				return err
			}
			if n == 0 {
				return ErrNotFound
			}
			for _, a := range alerted {
				_, _, left, err := tx.CountCheckInHosts(ctx, a)
				if err != nil {
					return err
				}
				if left > 0 {
					continue
				}
				ev, err := closeCheckIn(ctx, tx, a, "Machine "+strings.Join(hosts, ", ")+" was removed", now)
				if err != nil {
					return err
				}
				closed = append(closed, ev)
			}
			machines, err := closeMachines(ctx, tx, down, "The machine was removed", now)
			closed = append(closed, machines...)
			return err
		})
	})
	if err != nil {
		return err
	}
	s.raise(ctx, orgID, closed...)
	if name != "" {
		s.record(ctx, orgID, "check_in.remove_machines", name)
	} else {
		s.record(ctx, orgID, "check_in.remove_machine", strings.Join(hosts, ", "))
	}
	return nil
}
