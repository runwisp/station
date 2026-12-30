package checkinmgmt

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/auth/orgtoken"
	"github.com/runwisp/station-backend/internal/checkin"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
)

// PingKeyPrefix starts every ping key. The org rides in the key, packed with
// the secret (orgtoken), so the ping URL needs nothing else.
const PingKeyPrefix = "rwping_"

// pingSecretBytes is a ping key's random part.
const pingSecretBytes = 16

// maxKeyLen is more than any key the station made: a longer one is refused
// before it is looked up or remembered.
const maxKeyLen = 128

var (
	nameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	hostRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,252}$`)
)

// fold is how a name is stored: pings and people write it in any case.
func fold(name string) string { return strings.ToLower(strings.TrimSpace(name)) }

func foldAll(names []string) []string {
	out := slices.Clone(names)
	for i, n := range out {
		out[i] = fold(n)
	}
	return out
}

// NormalizeName lowercases a check-in name and checks it: letters, digits,
// dots, dashes and underscores, at most 64.
func NormalizeName(name string) (string, error) {
	n := fold(name)
	if !nameRE.MatchString(n) {
		return "", fmt.Errorf("%w: use letters, digits, dots, dashes and underscores, at most 64", ErrInvalidName)
	}
	// The dashboard's /check-ins/new is the setup page, so "new" can't be a name.
	if n == "new" {
		return "", fmt.Errorf("%w: \"new\" is reserved", ErrInvalidName)
	}
	return n, nil
}

// normalizeHost lowercases a machine name ("" stays: the pings name none).
func normalizeHost(host string) (string, error) {
	h := fold(host)
	if h != "" && !hostRE.MatchString(h) {
		return "", fmt.Errorf("%w: use letters, digits, dots, dashes and underscores", ErrInvalidHost)
	}
	return h, nil
}

func newPingKey(orgID string) (string, error) {
	packed, err := orgtoken.New(orgID, pingSecretBytes)
	return PingKeyPrefix + packed, err
}

// orgOfKey returns the org a ping key names, "" for a malformed key.
func orgOfKey(key string) string {
	packed, ok := strings.CutPrefix(key, PingKeyPrefix)
	if !ok || len(key) > maxKeyLen {
		return ""
	}
	return orgtoken.Org(packed, pingSecretBytes)
}

func sameKey(a, b string) bool {
	return a != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// PingInput is one ping to the public URL.
type PingInput struct {
	Key  string
	Name string
	// Host names the machine; "" when the ping doesn't.
	Host string
	// ExitCode is the job's: 0 is success, anything else failed.
	ExitCode int
}

// Normalize checks a ping's form and lowercases its names: what comes after
// may keep it in memory, and anyone can send one.
func (in *PingInput) Normalize() error {
	if orgOfKey(in.Key) == "" {
		return ErrUnknownKey
	}
	var err error
	if in.Name, err = NormalizeName(in.Name); err != nil {
		return err
	}
	in.Host, err = normalizeHost(in.Host)
	return err
}

// Ping records a ping. The first creates the check-in and the machine; one at
// a scheduled time makes the machine expected from then on. A job that starts
// to fail, and the end of a problem, raise a notification.
func (s *Service) Ping(ctx context.Context, in PingInput) error {
	if err := in.Normalize(); err != nil {
		return err
	}
	orgID, name, host := orgOfKey(in.Key), in.Name, in.Host
	var out pinged
	err := s.withRepo(ctx, orgID, func(repo Repo) error {
		keys, err := repo.GetPingKeys(ctx)
		if err != nil {
			return err
		}
		oldKey := sameKey(keys.Old, in.Key) && s.clock.Now().Before(keys.OldUntil)
		if !sameKey(keys.Current, in.Key) && !oldKey {
			return ErrUnknownKey
		}
		mu, _ := s.pinging.LoadOrStore(orgID, &sync.Mutex{})
		mu.(*sync.Mutex).Lock()
		defer mu.(*sync.Mutex).Unlock()
		now := s.clock.Now()
		return repo.RunInTx(ctx, func(tx Repo) error {
			out, err = record(ctx, tx, domain.CheckInHost{
				CheckIn: name, Host: host, FirstPingAt: now, LastPingAt: now, LastExitCode: in.ExitCode, OldKey: oldKey,
			})
			return err
		})
	})
	if err != nil {
		return err
	}
	s.wakeAt(orgID, out.due)
	ev := msg.NotificationRaisedEvent{TaskName: name}
	if host != "" {
		ev.Detail = "Machine " + host
	}
	switch {
	case out.failed:
		ev.Kind, ev.ExitCode = string(domain.KindCheckInFailed), &in.ExitCode
	case out.recovered:
		ev.Kind = string(domain.KindCheckInRecovered)
	}
	if ev.Kind != "" {
		out.machines = append(out.machines, ev)
	}
	s.raise(ctx, orgID, out.machines...)
	return nil
}

// pinged is what a ping changed.
type pinged struct {
	due       *time.Time // the machine's next deadline
	failed    bool       // the job started to fail
	recovered bool       // the check-in's last alerted machine is fine again
	// machines are the all-clears of machines that were down.
	machines []msg.NotificationRaisedEvent
}

// record stores a ping as h's new state, within a transaction.
func record(ctx context.Context, tx Repo, h domain.CheckInHost) (pinged, error) {
	var out pinged
	now := h.LastPingAt
	c, err := tx.GetCheckIn(ctx, h.CheckIn)
	if errors.Is(err, core.ErrNotFound) {
		c = domain.CheckIn{Name: h.CheckIn}
		err = create(ctx, tx, c, now)
	}
	if err != nil {
		return out, err
	}
	stored, joined, alerted, err := tx.CountCheckInHosts(ctx, h.CheckIn)
	if err != nil {
		return out, err
	}
	prev, err := tx.GetCheckInHost(ctx, h.CheckIn, h.Host)
	switch {
	case errors.Is(err, core.ErrNotFound):
		if stored >= maxHostsPerName {
			return out, fmt.Errorf("%w: at most %d machines per check-in", ErrLimit, maxHostsPerName)
		}
	case err != nil:
		return out, err
	default:
		h.FirstPingAt = prev.FirstPingAt
	}

	p := checkin.Judge(c, prev, now)
	h.Joined, h.LastLate = p.Joined, p.Late
	if h.Joined || joined == 0 {
		// A test is followed by the first scheduled ping, unless other machines
		// are the ones that ping on schedule.
		h.ExpectedAt, h.DueAt = checkin.Deadline(c, now, now)
	}
	out.due = h.DueAt
	if h.LastExitCode != 0 && !c.Disabled {
		h.Alerted = true
		out.failed = prev.LastExitCode == 0 || prev.MissedAt != nil || !prev.Alerted
	}
	if err := tx.SaveCheckInHost(ctx, h); err != nil {
		return out, err
	}
	ping := domain.CheckInPing{Host: h.Host, At: now, ExitCode: &h.LastExitCode, Late: p.Late, OffSchedule: p.OffSchedule}
	if err := tx.RecordCheckInPing(ctx, h.CheckIn, ping, p.Slot, checkin.KeepPings); err != nil {
		return out, err
	}
	if h.Joined {
		down, err := downMachines(ctx, tx, h.CheckIn)
		if err != nil {
			return out, err
		}
		delete(down, h.Host) // it pings: ClearMachineDown below
		if _, err := tx.SettleCheckInTests(ctx, h.CheckIn, now.Add(-checkin.TestExpires)); err != nil {
			return out, err
		}
		if out.machines, err = closeMachines(ctx, tx, down, "It isn't expected anymore", now); err != nil {
			return out, err
		}
	}
	if alerted > 0 {
		_, _, left, err := tx.CountCheckInHosts(ctx, h.CheckIn)
		if err != nil {
			return out, err
		}
		out.recovered = left == 0
	}
	if h.Host == "" {
		return out, nil
	}
	others, err := tx.ClearMachineDown(ctx, h.Host)
	if err != nil || (!others && !prev.Down) {
		return out, err
	}
	names, err := tx.MachineCheckIns(ctx, h.Host)
	out.machines = append(out.machines, msg.NotificationRaisedEvent{
		Kind: string(domain.KindMachineRecovered), TaskName: h.Host, CheckIns: names,
	})
	return out, err
}

// PingKey returns the org's ping keys, creating the first on demand.
func (s *Service) PingKey(ctx context.Context, orgID string) (domain.PingKeys, error) {
	keys, err := core.Query(ctx, s.repos, orgID, func(repo Repo) (domain.PingKeys, error) {
		if keys, err := repo.GetPingKeys(ctx); err != nil || keys.Current != "" {
			return keys, err
		}
		key, err := newPingKey(orgID)
		if err != nil {
			return domain.PingKeys{}, err
		}
		return repo.EnsurePingKey(ctx, key)
	})
	if keys.Old != "" && !s.clock.Now().Before(keys.OldUntil) {
		keys.Old, keys.OldUntil = "", time.Time{}
	}
	return keys, err
}

// RotatePingKey replaces the org's ping key. The old one keeps working for a
// week, so machines can move over.
func (s *Service) RotatePingKey(ctx context.Context, orgID string) (domain.PingKeys, error) {
	var keys domain.PingKeys
	err := s.withRepo(ctx, orgID, func(repo Repo) error {
		cur, err := repo.GetPingKeys(ctx)
		if err != nil {
			return err
		}
		key, err := newPingKey(orgID)
		if err != nil {
			return err
		}
		keys = domain.PingKeys{Current: key}
		if cur.Current != "" {
			keys.Old, keys.OldUntil = cur.Current, s.clock.Now().Add(oldKeyGrace)
		}
		return repo.RunInTx(ctx, func(tx Repo) error {
			if err := tx.MarkOldPingKey(ctx); err != nil {
				return err
			}
			return tx.SetPingKeys(ctx, keys)
		})
	})
	if err == nil {
		s.record(ctx, orgID, "check_in.key_rotate", "")
	}
	return keys, err
}
