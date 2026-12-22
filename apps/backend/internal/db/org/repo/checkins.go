package orgrepo

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"time"

	orgsqlc "github.com/runwisp/station-backend/internal/db/org/sqlc"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/ptr"
)

func checkInFromRow(r orgsqlc.Checkin) domain.CheckIn {
	return domain.CheckIn{
		Name:      r.Name,
		Cron:      r.Cron,
		Timezone:  r.Timezone,
		Late:      time.Duration(r.LateMs) * time.Millisecond,
		Disabled:  r.Disabled,
		CreatedAt: epochMSToTime(r.CreatedAt),
		UpdatedAt: epochMSToTime(r.UpdatedAt),
	}
}

func checkInHostFromRow(r orgsqlc.CheckinHost) domain.CheckInHost {
	return domain.CheckInHost{
		CheckIn:      r.Checkin,
		Host:         r.Host,
		FirstPingAt:  epochMSToTime(r.FirstPingAt),
		LastPingAt:   epochMSToTime(r.LastPingAt),
		LastExitCode: int(r.LastExitCode),
		LastLate:     time.Duration(r.LastLateMs) * time.Millisecond,
		Joined:       r.Joined,
		ExpectedAt:   nullableEpochMS(r.ExpectedAt),
		DueAt:        nullableEpochMS(r.DueAt),
		MissedAt:     nullableEpochMS(r.MissedAt),
		LastMissedAt: nullableEpochMS(r.LastMissedAt),
		Alerted:      r.Alerted,
		Down:         r.Down,
		Removed:      r.Removed,
		OldKey:       r.OldKey,
	}
}

func namesJSON(names []string) string {
	b, _ := json.Marshal(names) // []string always marshals
	return string(b)
}

// CreateCheckIn stores a new check-in; false when the name is taken.
func (r *Repo) CreateCheckIn(ctx context.Context, c domain.CheckIn, now time.Time) (bool, error) {
	n, err := r.q.InsertCheckin(ctx, orgsqlc.InsertCheckinParams{
		OrgID: r.orgID, Name: c.Name, Cron: c.Cron, Timezone: c.Timezone,
		LateMs: c.Late.Milliseconds(), Disabled: c.Disabled, Now: timeToEpochMS(now),
	})
	return n > 0, err
}

// UpdateCheckIn stores a check-in's settings.
func (r *Repo) UpdateCheckIn(ctx context.Context, c domain.CheckIn, now time.Time) error {
	return r.q.UpdateCheckin(ctx, orgsqlc.UpdateCheckinParams{
		OrgID: r.orgID, Name: c.Name, Cron: c.Cron, Timezone: c.Timezone,
		LateMs: c.Late.Milliseconds(), Disabled: c.Disabled, Now: timeToEpochMS(now),
	})
}

// GetCheckIn returns core.ErrNotFound for an unknown name.
func (r *Repo) GetCheckIn(ctx context.Context, name string) (domain.CheckIn, error) {
	row, err := r.q.GetCheckin(ctx, orgsqlc.GetCheckinParams{OrgID: r.orgID, Name: name})
	if err != nil {
		return domain.CheckIn{}, mapNotFound(err)
	}
	return checkInFromRow(row), nil
}

// CheckInsByName returns the named check-ins, in no particular order.
func (r *Repo) CheckInsByName(ctx context.Context, names []string) ([]domain.CheckIn, error) {
	rows, err := r.q.ListCheckinsByName(ctx, orgsqlc.ListCheckinsByNameParams{OrgID: r.orgID, NamesJson: namesJSON(names)})
	if err != nil {
		return nil, err
	}
	return mapRowsOK(rows, checkInFromRow), nil
}

func (r *Repo) CountCheckIns(ctx context.Context) (int, error) {
	n, err := r.q.CountCheckins(ctx, r.orgID)
	return int(n), err
}

// DeleteCheckIn removes the check-in with its machines and pings; false when
// there was none.
func (r *Repo) DeleteCheckIn(ctx context.Context, name string) (bool, error) {
	n, err := r.q.DeleteCheckin(ctx, orgsqlc.DeleteCheckinParams{OrgID: r.orgID, Name: name})
	return n > 0, err
}

// CheckInPage returns up to limit check-ins after the given one (nil for the
// first page), most in need first, and how many match in all.
func (r *Repo) CheckInPage(ctx context.Context, f domain.CheckInFilter, after *domain.CheckInRow, limit int, now time.Time) ([]domain.CheckInRow, int, error) {
	p := orgsqlc.ListCheckinPageParams{
		OrgID: r.orgID, Q: f.Q, Machine: f.Machine, OldKey: f.OldKey,
		AfterRank: -1, Limit: int64(limit), Now: timeToEpochMS(now),
	}
	if f.Names != nil {
		p.NamesJson = namesJSON(f.Names)
	}
	if after != nil {
		p.AfterRank, p.AfterName = int64(after.Rank), after.Name
	}
	rows, err := r.q.ListCheckinPage(ctx, p)
	if err != nil || len(rows) == 0 {
		return nil, 0, err
	}
	return mapRowsOK(rows, func(row orgsqlc.ListCheckinPageRow) domain.CheckInRow {
		return domain.CheckInRow{Name: row.Name, Rank: int(row.Rank)}
	}), int(rows[0].Total), nil
}

// CheckInMachineCounts returns how many machines the org's pings name, and how
// many last used a retired ping key.
func (r *Repo) CheckInMachineCounts(ctx context.Context) (machines, oldKey int, err error) {
	row, err := r.q.GetCheckinStats(ctx, r.orgID)
	return int(row.Machines), int(row.OldKey), err
}

// SearchCheckInMachines returns up to limit machine names containing q.
func (r *Repo) SearchCheckInMachines(ctx context.Context, q string, limit int) ([]string, error) {
	return r.q.SearchCheckinMachines(ctx, orgsqlc.SearchCheckinMachinesParams{OrgID: r.orgID, Q: q, Limit: int64(limit)})
}

// DownMachines returns up to limit machines that stopped pinging, latest
// first, and how many there are.
func (r *Repo) DownMachines(ctx context.Context, limit int) ([]domain.DownMachine, int, error) {
	rows, err := r.q.ListDownMachines(ctx, orgsqlc.ListDownMachinesParams{OrgID: r.orgID, Limit: int64(limit)})
	if err != nil || len(rows) == 0 {
		return nil, 0, err
	}
	return mapRowsOK(rows, func(m orgsqlc.ListDownMachinesRow) domain.DownMachine {
		return domain.DownMachine{Host: m.Host, LastPing: epochMSToTime(m.LastPingAt), Missed: int(m.Missed), Of: int(m.Checkins)}
	}), int(rows[0].Total), nil
}

// GetCheckInHost returns core.ErrNotFound for a machine that never pinged. A
// removed one is returned.
func (r *Repo) GetCheckInHost(ctx context.Context, name, host string) (domain.CheckInHost, error) {
	row, err := r.q.GetCheckinHost(ctx, orgsqlc.GetCheckinHostParams{OrgID: r.orgID, Checkin: name, Host: host})
	if err != nil {
		return domain.CheckInHost{}, mapNotFound(err)
	}
	return checkInHostFromRow(row), nil
}

// CountCheckInHosts counts a check-in's machines: all it stores, those that
// ping on schedule, and those with an alert of their own out.
func (r *Repo) CountCheckInHosts(ctx context.Context, name string) (stored, joined, alerted int, err error) {
	n, err := r.q.CountCheckinHosts(ctx, orgsqlc.CountCheckinHostsParams{OrgID: r.orgID, Checkin: name})
	return int(n.Stored), int(n.Joined), int(n.Alerted), err
}

// CheckInHosts returns the machines of the named check-ins, removed ones
// aside, by check-in and machine.
func (r *Repo) CheckInHosts(ctx context.Context, names []string) ([]domain.CheckInHost, error) {
	rows, err := r.q.ListCheckinHosts(ctx, orgsqlc.ListCheckinHostsParams{OrgID: r.orgID, NamesJson: namesJSON(names)})
	if err != nil {
		return nil, err
	}
	return mapRowsOK(rows, checkInHostFromRow), nil
}

// SaveCheckInHost creates or replaces a machine's row.
func (r *Repo) SaveCheckInHost(ctx context.Context, h domain.CheckInHost) error {
	return r.q.SaveCheckinHost(ctx, orgsqlc.SaveCheckinHostParams{
		OrgID: r.orgID, Checkin: h.CheckIn, Host: h.Host,
		FirstPingAt: timeToEpochMS(h.FirstPingAt), LastPingAt: timeToEpochMS(h.LastPingAt),
		LastExitCode: int64(h.LastExitCode), LastLateMs: h.LastLate.Milliseconds(), Joined: h.Joined,
		ExpectedAt: nullableTimeToEpochMS(h.ExpectedAt), DueAt: nullableTimeToEpochMS(h.DueAt),
		MissedAt: nullableTimeToEpochMS(h.MissedAt), LastMissedAt: nullableTimeToEpochMS(h.LastMissedAt),
		Alerted: h.Alerted, Down: h.Down, Removed: h.Removed, OldKey: h.OldKey,
	})
}

// SettleCheckInTests stops expecting pings from the machines that only sent
// tests, and removes those whose last one is older than expire. It returns the
// machines it changed.
func (r *Repo) SettleCheckInTests(ctx context.Context, name string, expire time.Time) ([]string, error) {
	return r.q.SettleCheckinTests(ctx, orgsqlc.SettleCheckinTestsParams{OrgID: r.orgID, Checkin: name, Expire: timeToEpochMS(expire)})
}

// RemoveCheckInHosts stops expecting the machines on a check-in, "" for every
// one; their pings stay.
func (r *Repo) RemoveCheckInHosts(ctx context.Context, name string, hosts []string) (int, error) {
	n, err := r.q.RemoveCheckinHosts(ctx, orgsqlc.RemoveCheckinHostsParams{OrgID: r.orgID, Checkin: name, HostsJson: namesJSON(hosts)})
	return int(n), err
}

// AlertedCheckIns names the check-ins with an alert of their own out for one
// of the machines, among them all or only the named one.
func (r *Repo) AlertedCheckIns(ctx context.Context, name string, hosts []string) ([]string, error) {
	return r.q.ListAlertedCheckins(ctx, orgsqlc.ListAlertedCheckinsParams{OrgID: r.orgID, Checkin: name, HostsJson: namesJSON(hosts)})
}

// DownHosts names the machines that are down on a check-in, "" for any.
func (r *Repo) DownHosts(ctx context.Context, name string) ([]string, error) {
	return r.q.ListDownHosts(ctx, orgsqlc.ListDownHostsParams{OrgID: r.orgID, Checkin: name})
}

// ClearMachineDown marks a machine as pinging again; false when it wasn't
// down.
func (r *Repo) ClearMachineDown(ctx context.Context, host string) (bool, error) {
	n, err := r.q.ClearMachineDown(ctx, orgsqlc.ClearMachineDownParams{OrgID: r.orgID, Host: host})
	return n > 0, err
}

// ListDueCheckInHosts returns up to limit machines whose due_at has passed.
func (r *Repo) ListDueCheckInHosts(ctx context.Context, now time.Time, limit int) ([]domain.CheckInHost, error) {
	ms := timeToEpochMS(now)
	rows, err := r.q.ListDueCheckinHosts(ctx, orgsqlc.ListDueCheckinHostsParams{OrgID: r.orgID, Now: &ms, Limit: int64(limit)})
	if err != nil {
		return nil, err
	}
	return mapRowsOK(rows, checkInHostFromRow), nil
}

// AdvanceCheckInHost moves an overdue machine to its next deadline; missed
// marks it so and records the missed ping at its expected time. False when a
// ping or another pass moved its deadline first.
func (r *Repo) AdvanceCheckInHost(ctx context.Context, h domain.CheckInHost, missed bool, expected, due *time.Time) (bool, error) {
	n, err := r.q.AdvanceCheckinHost(ctx, orgsqlc.AdvanceCheckinHostParams{
		OrgID: r.orgID, Checkin: h.CheckIn, Host: h.Host, Missed: missed, OldDueAt: nullableTimeToEpochMS(h.DueAt),
		ExpectedAt: nullableTimeToEpochMS(expected), DueAt: nullableTimeToEpochMS(due),
	})
	if err != nil || n == 0 {
		return false, err
	}
	if missed && h.ExpectedAt != nil {
		err = r.q.InsertCheckinPing(ctx, orgsqlc.InsertCheckinPingParams{
			OrgID: r.orgID, Checkin: h.CheckIn, Host: h.Host, At: timeToEpochMS(*h.ExpectedAt),
		})
	}
	return true, err
}

// MarkCheckInHostsAlerted notes that a missed alert covers the machines.
func (r *Repo) MarkCheckInHostsAlerted(ctx context.Context, name string, hosts []string) error {
	return r.q.MarkCheckinHostsAlerted(ctx, orgsqlc.MarkCheckinHostsAlertedParams{OrgID: r.orgID, Checkin: name, HostsJson: namesJSON(hosts)})
}

// MarkMachinesDown marks those of the machines that stopped pinging: two of
// their check-ins missed since their last ping of any. It returns the
// check-ins that turned.
func (r *Repo) MarkMachinesDown(ctx context.Context, hosts []string) ([]domain.DownCheckIn, error) {
	rows, err := r.q.MarkMachinesDown(ctx, orgsqlc.MarkMachinesDownParams{OrgID: r.orgID, HostsJson: namesJSON(hosts)})
	if err != nil {
		return nil, err
	}
	return mapRowsOK(rows, func(m orgsqlc.MarkMachinesDownRow) domain.DownCheckIn {
		return domain.DownCheckIn{
			CheckIn: m.Checkin, Host: m.Host, HadAlert: m.HadAlert, WasDown: m.WasDown,
			LastPing: epochMSToTime(m.LastPingAt), Missed: int(m.Missed),
		}
	}), nil
}

// RecordCheckInPing stores a ping, in place of the missed one at slot (zero
// for none), keeping the newest keep of its machine.
func (r *Repo) RecordCheckInPing(ctx context.Context, name string, p domain.CheckInPing, slot time.Time, keep int) error {
	exit := int64(ptr.Deref(p.ExitCode))
	if !slot.IsZero() {
		if err := r.q.DeleteMissedCheckinPing(ctx, orgsqlc.DeleteMissedCheckinPingParams{
			OrgID: r.orgID, Checkin: name, Host: p.Host, At: timeToEpochMS(slot),
		}); err != nil {
			return err
		}
	}
	if err := r.q.InsertCheckinPing(ctx, orgsqlc.InsertCheckinPingParams{
		OrgID: r.orgID, Checkin: name, Host: p.Host, At: timeToEpochMS(p.At), ExitCode: &exit,
		LateMs: p.Late.Milliseconds(), OffSchedule: p.OffSchedule,
	}); err != nil {
		return err
	}
	return r.q.PruneCheckinPings(ctx, orgsqlc.PruneCheckinPingsParams{OrgID: r.orgID, Checkin: name, Host: p.Host, Keep: int64(keep)})
}

// CheckInPingsPage returns up to limit pings and missed ones, newest first.
func (r *Repo) CheckInPingsPage(ctx context.Context, name string, f domain.CheckInPingFilter, limit int) ([]domain.CheckInPing, error) {
	ms := func(t time.Time, zero int64) int64 {
		if t.IsZero() {
			return zero
		}
		return timeToEpochMS(t)
	}
	rows, err := r.q.ListCheckinPingsPage(ctx, orgsqlc.ListCheckinPingsPageParams{
		OrgID: r.orgID, Checkin: name, OnlyHost: f.Host, OnlyBad: f.Bad, Limit: int64(limit),
		FromAt: ms(f.From, 0), ToAt: ms(f.To, math.MaxInt64),
		BeforeAt: ms(f.BeforeAt, math.MaxInt64), BeforeHost: f.BeforeHost,
	})
	if err != nil {
		return nil, err
	}
	return mapRowsOK(rows, func(p orgsqlc.ListCheckinPingsPageRow) domain.CheckInPing {
		return domain.CheckInPing{
			Host: p.Host, At: epochMSToTime(p.At), ExitCode: nullableInt64ToInt(p.ExitCode),
			Late: time.Duration(p.LateMs) * time.Millisecond, OffSchedule: p.OffSchedule,
		}
	}), nil
}

// CheckInRunsSince returns the scheduled pings and missed ones from from on,
// oldest first, of one machine or of every one when host is "".
func (r *Repo) CheckInRunsSince(ctx context.Context, name, host string, from time.Time) ([]domain.CheckInPing, error) {
	rows, err := r.q.ListCheckinRunsSince(ctx, orgsqlc.ListCheckinRunsSinceParams{
		OrgID: r.orgID, Checkin: name, OnlyHost: host, FromAt: timeToEpochMS(from),
	})
	if err != nil {
		return nil, err
	}
	return mapRowsOK(rows, func(p orgsqlc.ListCheckinRunsSinceRow) domain.CheckInPing {
		return domain.CheckInPing{
			Host: p.Host, At: epochMSToTime(p.At), ExitCode: nullableInt64ToInt(p.ExitCode),
			Late: time.Duration(p.LateMs) * time.Millisecond,
		}
	}), nil
}

// MarkOldPingKey notes that every machine last pinged with a key a rotation
// just retired.
func (r *Repo) MarkOldPingKey(ctx context.Context) error { return r.q.MarkOldPingKey(ctx, r.orgID) }

// GetPingKeys returns the org's ping keys; Current is "" before the first.
func (r *Repo) GetPingKeys(ctx context.Context) (domain.PingKeys, error) {
	row, err := r.q.GetPingKeys(ctx, r.orgID)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.PingKeys{}, nil
	}
	if err != nil {
		return domain.PingKeys{}, err
	}
	return pingKeys(row.PingKey, row.PingKeyOld, row.PingKeyOldUntil), nil
}

// EnsurePingKey returns the org's ping keys, storing fresh as the key when
// the org has none yet.
func (r *Repo) EnsurePingKey(ctx context.Context, fresh string) (domain.PingKeys, error) {
	row, err := r.q.EnsurePingKey(ctx, orgsqlc.EnsurePingKeyParams{OrgID: r.orgID, PingKey: fresh})
	if err != nil {
		return domain.PingKeys{}, err
	}
	return pingKeys(row.PingKey, row.PingKeyOld, row.PingKeyOldUntil), nil
}

func (r *Repo) SetPingKeys(ctx context.Context, k domain.PingKeys) error {
	var until *int64
	if !k.OldUntil.IsZero() {
		ms := timeToEpochMS(k.OldUntil)
		until = &ms
	}
	return r.q.SetPingKeys(ctx, orgsqlc.SetPingKeysParams{
		OrgID: r.orgID, PingKey: ptr.NilIfZero(k.Current), PingKeyOld: ptr.NilIfZero(k.Old), PingKeyOldUntil: until,
	})
}

func pingKeys(cur, old *string, until *int64) domain.PingKeys {
	k := domain.PingKeys{Current: ptr.Deref(cur), Old: ptr.Deref(old)}
	if until != nil {
		k.OldUntil = epochMSToTime(*until)
	}
	return k
}
