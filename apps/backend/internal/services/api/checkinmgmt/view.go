package checkinmgmt

import (
	"context"
	"slices"
	"time"

	"github.com/runwisp/station-backend/internal/checkin"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
)

const (
	// namesShown is how many machine names a row spells out.
	namesShown = 3
	// downShown is how many down machines the list returns.
	downShown = 20
	// matchesShown is how many machines a search offers to filter by.
	matchesShown = 5
	// slotsShown is how many expected pings the history bars cover, and
	// stripsUpTo the most machines that get a bar each.
	slotsShown = 30
	stripsUpTo = 20
)

// Row is a check-in in the list: its state, and its machines as counts plus
// the few names worth reading.
type Row struct {
	domain.CheckIn
	State domain.CheckInState
	// Machines ping it on schedule (or at all, while none does). Machine is
	// the name when there is one.
	Machines int
	Machine  string
	// Failed, Missed and LateCount count the machines in trouble of their own;
	// Trouble names the first ones, worst first.
	Failed, Missed, LateCount int
	Trouble                   []string
	// Down counts the machines that stopped pinging; DownNames the first ones.
	Down      int
	DownNames []string
	// LastPingAt is the latest ping, or with a failed or missed machine, that
	// machine's; LastMachine sent it.
	LastPingAt  *time.Time
	LastMachine string
	// Since is when it last started to need attention.
	Since *time.Time
	// NextAt is the next expected ping.
	NextAt *time.Time
}

// List is one page of check-ins, with what the page shows around them.
type List struct {
	Rows  []Row
	Total int
	// Next resumes the list after the last row, nil on the last page.
	Next *domain.CheckInRow
	// Machines is how many the org's pings name.
	Machines int
	// Matches are machines the search matches.
	Matches []string
	// Down are the machines that stopped pinging, of DownTotal.
	Down      []domain.DownMachine
	DownTotal int
	// OldKeyMachines still ping with a key that stops working at OldKeyUntil.
	OldKeyMachines int
	OldKeyUntil    *time.Time
}

func row(c domain.CheckIn, hosts []domain.CheckInHost, now time.Time) Row {
	r := Row{CheckIn: c, State: checkin.State(c, hosts, now), Trouble: []string{}, DownNames: []string{}}
	hosts = slices.Clone(hosts)
	slices.SortStableFunc(hosts, func(a, b domain.CheckInHost) int {
		return checkin.Rank(checkin.HostState(c, a, now)) - checkin.Rank(checkin.HostState(c, b, now))
	})
	expected := slices.DeleteFunc(slices.Clone(hosts), func(h domain.CheckInHost) bool { return !h.Joined })
	if len(expected) == 0 || c.Cron == "" {
		expected = hosts
	}
	if r.Machines = len(expected); r.Machines == 1 {
		r.Machine = expected[0].Host
	}
	last := func(h domain.CheckInHost) {
		if r.LastPingAt == nil || h.LastPingAt.After(*r.LastPingAt) {
			r.LastPingAt, r.LastMachine = &h.LastPingAt, h.Host
		}
	}
	for _, h := range hosts {
		last(h)
		if h.ExpectedAt != nil && (r.NextAt == nil || h.ExpectedAt.Before(*r.NextAt)) {
			r.NextAt = h.ExpectedAt
		}
		if h.Down {
			if r.Down++; r.Down <= namesShown {
				r.DownNames = append(r.DownNames, h.Host)
			}
			continue
		}
		since := h.LastPingAt
		switch checkin.HostState(c, h, now) {
		case domain.CheckInFailed:
			r.Failed++
		case domain.CheckInMissed:
			r.Missed++
			if h.MissedAt != nil {
				since = *h.MissedAt
			} else {
				since = *h.DueAt
			}
		case domain.CheckInLate:
			r.LateCount++
			since = time.Time{}
		default:
			continue
		}
		if len(r.Trouble) < namesShown && h.Host != "" {
			r.Trouble = append(r.Trouble, h.Host)
		}
		if !since.IsZero() && (r.Since == nil || since.After(*r.Since)) {
			r.Since = &since
		}
	}
	if r.Failed+r.Missed > 0 {
		r.LastPingAt = nil
		last(hosts[slices.IndexFunc(hosts, func(h domain.CheckInHost) bool { return !h.Down })])
	}
	return r
}

// List returns up to limit check-ins after the given one (nil for the first
// page), most in need first.
func (s *Service) List(ctx context.Context, orgID string, f domain.CheckInFilter, after *domain.CheckInRow, limit int) (List, error) {
	f.Machine, f.Names = fold(f.Machine), foldAll(f.Names)
	out := List{Rows: []Row{}, Matches: []string{}}
	now := s.clock.Now()
	err := s.withRepo(ctx, orgID, func(repo Repo) error {
		page, total, err := repo.CheckInPage(ctx, f, after, limit+1, now)
		if err != nil {
			return err
		}
		out.Total = total
		if len(page) > limit {
			page = page[:limit]
			out.Next = &page[limit-1]
		}
		if out.Rows, err = rows(ctx, repo, page, f.Machine, now); err != nil {
			return err
		}
		var oldKey int
		if out.Machines, oldKey, err = repo.CheckInMachineCounts(ctx); err != nil {
			return err
		}
		if oldKey > 0 {
			keys, err := repo.GetPingKeys(ctx)
			if err != nil {
				return err
			}
			if keys.Old != "" && now.Before(keys.OldUntil) {
				out.OldKeyMachines, out.OldKeyUntil = oldKey, &keys.OldUntil
			}
		}
		if f.Q != "" && f.Machine == "" {
			if out.Matches, err = repo.SearchCheckInMachines(ctx, f.Q, matchesShown); err != nil {
				return err
			}
		}
		out.Down, out.DownTotal, err = repo.DownMachines(ctx, downShown)
		return err
	})
	return out, err
}

func rows(ctx context.Context, repo Repo, page []domain.CheckInRow, machine string, now time.Time) ([]Row, error) {
	out := make([]Row, 0, len(page))
	if len(page) == 0 {
		return out, nil
	}
	names := make([]string, len(page))
	for i, p := range page {
		names[i] = p.Name
	}
	cs, err := repo.CheckInsByName(ctx, names)
	if err != nil {
		return nil, err
	}
	hosts, err := repo.CheckInHosts(ctx, names)
	if err != nil {
		return nil, err
	}
	byName := map[string]domain.CheckIn{}
	for _, c := range cs {
		byName[c.Name] = c
	}
	of := map[string][]domain.CheckInHost{}
	for _, h := range hosts {
		if machine == "" || h.Host == machine {
			of[h.CheckIn] = append(of[h.CheckIn], h)
		}
	}
	for _, n := range names {
		if c, ok := byName[n]; ok { // else deleted since the page was read
			out = append(out, row(c, of[n], now))
		}
	}
	return out, nil
}

// HostView is a machine with its state now.
type HostView struct {
	domain.CheckInHost
	State domain.CheckInState
}

// Cell is what became of one expected ping: "none" before the machine's first
// ping or while it is awaited.
type Cell string

const (
	CellNone   Cell = "none"
	CellOK     Cell = "ok"
	CellLate   Cell = "late"
	CellMissed Cell = "missed"
	CellFailed Cell = "failed"
)

// Strip is a machine's history bar, one cell per slot.
type Strip struct {
	Host  string
	Cells []Cell
}

// Detail is a check-in's page.
type Detail struct {
	Row
	// Hosts are its machines, most in need first.
	Hosts []HostView
	// AllowedLate is how late a ping may be now, AutoLate when nobody sets it.
	AllowedLate, AutoLate time.Duration
	// Slots are the last expected pings, oldest first, and Strips what each
	// machine made of them. With many machines Bad counts, per slot, those
	// that missed it or failed instead.
	Slots  []time.Time
	Strips []Strip
	Bad    []int
}

// Get returns one check-in with its machines and recent history, of one
// machine when given.
func (s *Service) Get(ctx context.Context, orgID, name, machine string) (Detail, error) {
	name, machine = fold(name), fold(machine)
	d := Detail{Slots: []time.Time{}, Strips: []Strip{}, Bad: []int{}}
	now := s.clock.Now()
	err := s.withRepo(ctx, orgID, func(repo Repo) error {
		c, err := repo.GetCheckIn(ctx, name)
		if err != nil {
			return core.NotFoundAs(err, ErrNotFound)
		}
		hosts, err := repo.CheckInHosts(ctx, []string{name})
		if err != nil {
			return err
		}
		d.Row = row(c, hosts, now)
		d.Hosts = make([]HostView, len(hosts))
		for i, h := range hosts {
			d.Hosts[i] = HostView{CheckInHost: h, State: checkin.HostState(c, h, now)}
		}
		slices.SortStableFunc(d.Hosts, func(a, b HostView) int { return checkin.Rank(a.State) - checkin.Rank(b.State) })
		auto := c
		auto.Late = 0
		d.AllowedLate, d.AutoLate = checkin.AllowedLate(c, now), checkin.AllowedLate(auto, now)

		slots := checkin.Slots(c, now, slotsShown)
		if len(slots) == 0 || len(hosts) == 0 {
			return nil
		}
		runs, err := repo.CheckInRunsSince(ctx, name, machine, slots[0].Add(-time.Hour))
		if err != nil {
			return err
		}
		d.Slots = slots
		d.Strips = strips(c, d.Hosts, machine, slots, runs)
		if len(d.Strips) > stripsUpTo {
			d.Bad = make([]int, len(slots))
			for _, st := range d.Strips {
				for i, cell := range st.Cells {
					if cell == CellMissed || cell == CellFailed {
						d.Bad[i]++
					}
				}
			}
			d.Strips = []Strip{}
		}
		return nil
	})
	return d, err
}

func strips(c domain.CheckIn, hosts []HostView, machine string, slots []time.Time, runs []domain.CheckInPing) []Strip {
	out := []Strip{}
	at := map[string]int{}
	for _, h := range hosts {
		if machine != "" && h.Host != machine {
			continue
		}
		cells := slices.Repeat([]Cell{CellNone}, len(slots))
		if h.State == domain.CheckInLate {
			cells[len(cells)-1] = CellLate
		}
		at[h.Host] = len(out)
		out = append(out, Strip{Host: h.Host, Cells: cells})
	}
	for _, p := range runs {
		i := checkin.SlotOf(c, slots, p.At)
		st, ok := at[p.Host]
		if i < 0 || !ok {
			continue
		}
		cell := CellOK
		switch {
		case p.ExitCode == nil:
			cell = CellMissed
		case *p.ExitCode != 0:
			cell = CellFailed
		case p.Late > 0:
			cell = CellLate
		}
		out[st].Cells[i] = cell
	}
	return out
}

// Pings returns up to limit of a check-in's pings, newest first.
func (s *Service) Pings(ctx context.Context, orgID, name string, f domain.CheckInPingFilter, limit int) ([]domain.CheckInPing, error) {
	name, f.Host = fold(name), fold(f.Host)
	return core.Query(ctx, s.repos, orgID, func(repo Repo) ([]domain.CheckInPing, error) {
		if _, err := repo.GetCheckIn(ctx, name); err != nil {
			return nil, core.NotFoundAs(err, ErrNotFound)
		}
		return repo.CheckInPingsPage(ctx, name, f, limit)
	})
}
