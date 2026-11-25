package licensing

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/platform/licenseserver"
)

// DefaultServer is the license server keys are leased from.
const DefaultServer = "https://license.runwisp.com"

const (
	// renewEvery is how often a lease is renewed. A lease runs for up to 7
	// days, so the server can be unreachable for a week before it lapses.
	renewEvery = 24 * time.Hour
	// retryAfter is the wait after a renewal that didn't reach the server.
	retryAfter = time.Hour
)

// ErrKeySetByEnv refuses SetKey while RUNWISP_LICENSE_KEY is set.
var ErrKeySetByEnv = &core.LicenseKeyError{Reason: "the license key is set by RUNWISP_LICENSE_KEY; change it there"}

// RefusedError is the license server turning a key down.
type RefusedError struct {
	// Reason is the server's code: unknown, expired, dev_build,
	// not_early_access, early_access_ended, in_use, moved or move_limit.
	Reason   string
	LastSeen *time.Time
}

func (e *RefusedError) Error() string {
	switch e.Reason {
	case "unknown":
		return "the license server doesn't know this key"
	case "expired":
		return "this license key has expired"
	case "dev_build":
		return "Early Access keys only work on official release builds"
	case "not_early_access":
		return "Early Access keys only work on Early Access releases; this release needs a paid key"
	case "early_access_ended":
		return "this release is past its 90 days on the Early Access key; update to the latest release and the key works again"
	case "in_use":
		if e.LastSeen != nil {
			return "this key is in use on another station (last seen " + e.LastSeen.Format(time.DateOnly) + ")"
		}
		return "this key is in use on another station"
	case "moved":
		return "this key was moved to another station"
	case "move_limit":
		return "this key was moved too often recently; contact wisp@runwisp.com"
	}
	return "the license server refused this key: " + e.Reason
}

// loadLease restores the stored key and its lease. Callers own s.
func (s *Service) loadLease(ctx context.Context) error {
	id, err := s.store.InstallationID(ctx)
	if err != nil {
		return fmt.Errorf("licensing: installation id: %w", err)
	}
	stored, err := s.store.LicenseLease(ctx)
	if err != nil {
		return fmt.Errorf("licensing: stored key: %w", err)
	}
	s.installation, s.settingsKey = id, stored.Key
	if s.envKey == "" {
		s.useKey(stored.Key, "settings")
	}
	// The stored lease is the one of the stored key; an environment key that
	// replaced it starts without one.
	if s.key == "" || stored.Key != s.key {
		return nil
	}
	s.renewedAt, s.renewErr = stored.RenewedAt, stored.Error
	if stored.RenewedAt != nil {
		s.nextRenew = stored.RenewedAt.Add(renewEvery)
	}
	if l, err := ParseLease(stored.Lease); err == nil && l.Installation == id {
		s.lease, s.rawLease = &l, stored.Lease
	}
	return nil
}

// renewIfDue renews the key's lease once a day, or an hour after
// a renewal that didn't reach the server.
func (s *Service) renewIfDue(ctx context.Context) {
	s.mu.Lock()
	due := s.key != "" && !s.clock.Now().Before(s.nextRenew)
	s.mu.Unlock()
	if due {
		_ = s.renew(ctx, false)
	}
}

// renew asks the license server for a fresh lease; move takes the key over
// from another station.
func (s *Service) renew(ctx context.Context, move bool) error {
	s.renewMu.Lock()
	defer s.renewMu.Unlock()
	s.mu.Lock()
	key := s.key
	s.mu.Unlock()
	if key == "" {
		return nil
	}
	lease, err := s.fetchLease(ctx, key, move)
	return s.applyLease(ctx, key, lease, err)
}

// fetchLease requests a lease for key, sending the meters.
func (s *Service) fetchLease(ctx context.Context, key string, move bool) (signedLease, error) {
	users, err := s.store.CountUsers(ctx)
	if err != nil {
		return signedLease{}, fmt.Errorf("licensing: count users: %w", err)
	}
	s.mu.Lock()
	machines := s.machines
	s.mu.Unlock()
	return s.requestLease(ctx, key, machines, int(users), move)
}

// applyLease records the outcome of a lease request for key and returns err.
// A refusal drops the lease (the installation runs as Community); a server
// that can't be reached leaves the lease to run out. Callers hold renewMu.
func (s *Service) applyLease(ctx context.Context, key string, lease signedLease, err error) error {
	now := s.clock.Now().UTC()
	s.mu.Lock()
	if s.key != key { // the key changed meanwhile
		s.mu.Unlock()
		return err
	}
	var refused *RefusedError
	switch {
	case err == nil:
		s.lease, s.rawLease, s.renewedAt, s.renewErr, s.inUse = &lease.key, lease.raw, &now, "", false
		s.nextRenew, s.expiredLogged = now.Add(renewEvery), false
		s.logger.Info("license lease renewed", "licensee", lease.key.Licensee, "kind", lease.key.Kind, "until", lease.key.LeaseUntil.Format(time.DateOnly))
	case errors.As(err, &refused):
		s.lease, s.rawLease, s.renewErr = nil, "", err.Error()
		s.inUse = refused.Reason == "in_use"
		s.nextRenew = now.Add(renewEvery)
		s.logger.Error("the license server refused the license key, running as Community", "err", err)
	default:
		s.renewErr, s.nextRenew = err.Error(), now.Add(retryAfter)
		until := "none"
		if s.lease != nil {
			until = s.lease.LeaseUntil.Format(time.DateOnly)
		}
		s.logger.Warn("license lease renewal failed; retrying in an hour", "leaseUntil", until, "err", err)
	}
	row := core.LicenseLease{Key: key, Lease: s.rawLease, RenewedAt: s.renewedAt, Error: s.renewErr}
	s.mu.Unlock()

	if serr := s.store.SetLicenseLease(ctx, row); serr != nil {
		s.logger.Warn("licensing: store lease", "err", serr)
	}
	if eerr := s.evaluate(ctx); eerr != nil {
		s.logger.Warn("licensing: evaluate", "err", eerr)
	}
	return err
}

type signedLease struct {
	key Key
	raw string
}

// LeaseServer is the license server.
type LeaseServer interface {
	Lease(ctx context.Context, r licenseserver.Request) (licenseserver.Reply, error)
}

func (s *Service) requestLease(ctx context.Context, key string, machines, users int, move bool) (signedLease, error) {
	out, err := s.leases.Lease(ctx, licenseserver.Request{Key: key, InstallationID: s.installation, Version: s.version, Machines: machines, Users: users, Move: move})
	if err != nil {
		return signedLease{}, err
	}
	if out.Reason != "" {
		return signedLease{}, &RefusedError{Reason: out.Reason, LastSeen: out.LastSeen}
	}
	k, err := ParseLease(out.Lease)
	if err != nil {
		return signedLease{}, fmt.Errorf("license server: %w", err)
	}
	if k.Installation != s.installation {
		return signedLease{}, errors.New("license server: lease is for another installation")
	}
	return signedLease{key: k, raw: out.Lease}, nil
}

// SetKey stores a license key set from the dashboard; "" removes it. A key
// replaces the current one only once the license server leased it, or said
// it is in use on another station (Move takes it over); otherwise the
// current key stays as it was.
func (s *Service) SetKey(ctx context.Context, key string) error {
	if s.envKey != "" {
		return ErrKeySetByEnv
	}
	key = strings.TrimSpace(key)
	if key != "" && !isKey(key) {
		return &core.LicenseKeyError{Reason: "this is not a license key; keys start with rwlic_"}
	}
	if key == "" {
		s.renewMu.Lock()
		defer s.renewMu.Unlock()
		s.mu.Lock()
		s.settingsKey = key
		s.useKey(key, "settings")
		s.mu.Unlock()
		if err := s.store.SetLicenseLease(ctx, core.LicenseLease{Key: key}); err != nil {
			return err
		}
		return s.evaluate(ctx)
	}

	s.renewMu.Lock()
	defer s.renewMu.Unlock()
	lease, err := s.fetchLease(ctx, key, false)
	var refused *RefusedError
	if err != nil && (!errors.As(err, &refused) || refused.Reason != "in_use") {
		return &core.LicenseKeyError{Reason: err.Error()}
	}
	s.mu.Lock()
	s.settingsKey = key
	s.useKey(key, "settings")
	s.mu.Unlock()
	_ = s.applyLease(ctx, key, lease, err)
	return nil
}

// Move takes the key over from the station it is active on.
func (s *Service) Move(ctx context.Context) error {
	s.mu.Lock()
	key := s.key
	s.mu.Unlock()
	if key == "" {
		return &core.LicenseKeyError{Reason: "no license key is set"}
	}
	if err := s.renew(ctx, true); err != nil {
		return &core.LicenseKeyError{Reason: err.Error()}
	}
	return nil
}
