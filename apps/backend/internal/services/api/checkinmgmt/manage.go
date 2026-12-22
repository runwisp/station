package checkinmgmt

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/runwisp/station-backend/internal/checkin"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/cron"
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
	if every, ok := strings.CutPrefix(in.Cron, "@every "); ok {
		if d, err := time.ParseDuration(every); err != nil || d < time.Minute {
			return fmt.Errorf("%w: a ping can be expected once a minute at most", ErrInvalid)
		}
	}
	if in.Timezone != "" {
		if _, err := time.LoadLocation(in.Timezone); err != nil {
			return fmt.Errorf("%w: unknown time zone %q", ErrInvalid, in.Timezone)
		}
	}
	if in.Late < 0 || in.Late > maxLate {
		return fmt.Errorf("%w: a ping can be at most 7 days late", ErrInvalid)
	}
	return nil
}

func (in Settings) of(name string) domain.CheckIn {
	return domain.CheckIn{Name: name, Cron: in.Cron, Timezone: in.Timezone, Late: in.Late, Disabled: in.Disabled}
}

// create stores a new check-in within the org's limit; false when the name is
// taken.
func create(ctx context.Context, tx Repo, c domain.CheckIn, now time.Time) (bool, error) {
	n, err := tx.CountCheckIns(ctx)
	if err != nil {
		return false, err
	}
	if n >= maxCheckIns {
		return false, fmt.Errorf("%w: at most %d per organization", ErrLimit, maxCheckIns)
	}
	return tx.CreateCheckIn(ctx, c, now)
}

// change stores c's new settings and what they mean for its machines, and
// returns the soonest deadline. A new schedule, like enabling, starts from
// now: nothing it would have expected before counts.
func change(ctx context.Context, tx Repo, prev, c domain.CheckIn, now time.Time) (*time.Time, error) {
	c.CreatedAt, c.UpdatedAt = prev.CreatedAt, prev.UpdatedAt
	if c == prev {
		return nil, nil
	}
	if err := tx.UpdateCheckIn(ctx, c, now); err != nil {
		return nil, err
	}
	hosts, err := tx.CheckInHosts(ctx, []string{c.Name})
	if err != nil {
		return nil, err
	}
	fresh := c.Cron != prev.Cron || c.Timezone != prev.Timezone || c.Disabled != prev.Disabled
	joined := false
	for i, h := range hosts {
		hosts[i].Joined = checkin.Rejoin(c, h, now)
		joined = joined || hosts[i].Joined
	}
	var soonest *time.Time
	alerted := false
	var wasDown []string
	for _, h := range hosts {
		last := h.LastPingAt
		if fresh {
			if h.Down {
				wasDown = append(wasDown, h.Host)
			}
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
			return nil, err
		}
	}
	if !alerted {
		if err := tx.ResolveNotifications(ctx, "", "", c.Name, checkin.OwnAlerts, now); err != nil {
			return nil, err
		}
	}
	return soonest, resolveMachines(ctx, tx, wasDown, now)
}

// resolveMachines resolves the alerts of those of the machines that aren't
// down on any check-in anymore.
func resolveMachines(ctx context.Context, tx Repo, hosts []string, now time.Time) error {
	if len(hosts) == 0 {
		return nil
	}
	down, err := tx.DownHosts(ctx, "")
	if err != nil {
		return err
	}
	for _, h := range hosts {
		if slices.Contains(down, h) {
			continue
		}
		if err := tx.ResolveNotifications(ctx, "", "", h, []string{string(domain.KindMachineMissed)}, now); err != nil {
			return err
		}
	}
	return nil
}

// Create sets check-ins up ahead of their first ping. One that exists keeps
// its settings, and takes the schedule only when it has none.
func (s *Service) Create(ctx context.Context, orgID string, in map[string]Settings) error {
	cs := make([]domain.CheckIn, 0, len(in))
	for raw, set := range in {
		name, err := NormalizeName(raw)
		if err != nil {
			return err
		}
		if err := set.validate(); err != nil {
			return err
		}
		cs = append(cs, set.of(name))
	}
	now := s.clock.Now()
	var (
		soonest *time.Time
		created []string
	)
	err := s.withRepo(ctx, orgID, func(repo Repo) error {
		return repo.RunInTx(ctx, func(tx Repo) error {
			soonest, created = nil, nil
			for _, c := range cs {
				prev, err := tx.GetCheckIn(ctx, c.Name)
				if errors.Is(err, core.ErrNotFound) {
					if _, err = create(ctx, tx, c, now); err == nil {
						created = append(created, c.Name)
					}
				} else if err == nil && prev.Cron == "" && c.Cron != "" {
					next := prev
					next.Cron, next.Timezone = c.Cron, c.Timezone
					var due *time.Time
					if due, err = change(ctx, tx, prev, next, now); due != nil && (soonest == nil || due.Before(*soonest)) {
						soonest = due
					}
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
	s.wakeAt(ctx, orgID, soonest)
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
	return s.save(ctx, orgID, name, false, func(cur *Settings) *Settings {
		if in.Cron != nil {
			cur.Cron = *in.Cron
		}
		if in.Timezone != nil {
			cur.Timezone = *in.Timezone
		}
		if in.Late != nil {
			cur.Late = *in.Late
		}
		if in.Disabled != nil {
			cur.Disabled = *in.Disabled
		}
		return cur
	})
}

func (s *Service) save(ctx context.Context, orgID, name string, upsert bool, edit func(*Settings) *Settings) (Row, error) {
	var (
		out     Row
		soonest *time.Time
		action  string
	)
	now := s.clock.Now()
	err := s.withRepo(ctx, orgID, func(repo Repo) error {
		return repo.RunInTx(ctx, func(tx Repo) error {
			prev, err := tx.GetCheckIn(ctx, name)
			missing := errors.Is(err, core.ErrNotFound)
			if err != nil && (!missing || !upsert) {
				return notFound(err)
			}
			set := edit(&Settings{Cron: prev.Cron, Timezone: prev.Timezone, Late: prev.Late, Disabled: prev.Disabled})
			if err := set.validate(); err != nil {
				return err
			}
			action, soonest = "check_in.update", nil
			if missing {
				action = "check_in.create"
				_, err = create(ctx, tx, set.of(name), now)
			} else {
				soonest, err = change(ctx, tx, prev, set.of(name), now)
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
	s.wakeAt(ctx, orgID, soonest)
	s.record(ctx, orgID, action, name)
	return out, nil
}

// Delete removes a check-in with its machines and pings. A machine that
// pings it again creates it anew.
func (s *Service) Delete(ctx context.Context, orgID, name string) error {
	now := s.clock.Now()
	err := s.withRepo(ctx, orgID, func(repo Repo) error {
		return repo.RunInTx(ctx, func(tx Repo) error {
			wasDown, err := tx.DownHosts(ctx, name)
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
			if err := tx.ResolveNotifications(ctx, "", "", name, checkin.OwnAlerts, now); err != nil {
				return err
			}
			return resolveMachines(ctx, tx, wasDown, now)
		})
	})
	if err == nil {
		s.record(ctx, orgID, "check_in.delete", name)
	}
	return err
}

// RemoveMachines stops expecting pings from machines, on one check-in or, with
// name "", on every one. Their history stays, and a machine that pings again
// is back.
func (s *Service) RemoveMachines(ctx context.Context, orgID, name string, hosts []string) error {
	now := s.clock.Now()
	err := s.withRepo(ctx, orgID, func(repo Repo) error {
		return repo.RunInTx(ctx, func(tx Repo) error {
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
				if err := tx.ResolveNotifications(ctx, "", "", a, checkin.OwnAlerts, now); err != nil {
					return err
				}
			}
			return resolveMachines(ctx, tx, hosts, now)
		})
	})
	if err != nil {
		return err
	}
	if name != "" {
		s.record(ctx, orgID, "check_in.remove_machines", name)
	} else {
		s.record(ctx, orgID, "check_in.remove_machine", strings.Join(hosts, ", "))
	}
	return nil
}

func notFound(err error) error {
	if errors.Is(err, core.ErrNotFound) {
		return ErrNotFound
	}
	return err
}
