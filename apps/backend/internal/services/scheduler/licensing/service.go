package licensing

import (
	"cmp"
	"context"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/platform/licenseserver"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

const (
	// Window is how far back the meter looks.
	Window = 30 * 24 * time.Hour
	// windowHours is the number of hourly samples Window holds.
	windowHours = int(Window / time.Hour)
	// bootSample is when Run takes its first sample: late enough for the
	// fleet to have reconnected.
	bootSample = 5 * time.Minute
)

// Store is the platform-DB surface the license keeps its state in. The meter
// is disposable: losing its rows only makes it more lenient.
type Store interface {
	RecordLicenseSample(ctx context.Context, hour time.Time, machines int, cutoff time.Time) error
	LicenseSamplesSince(ctx context.Context, since time.Time) ([]int, error)
	LicenseLease(ctx context.Context) (core.LicenseLease, error)
	SetLicenseLease(ctx context.Context, l core.LicenseLease) error
	InstallationID(ctx context.Context) (string, error)
	CountUsers(ctx context.Context) (int64, error)
}

// Deps groups the Service constructor arguments.
type Deps struct {
	// Key is RUNWISP_LICENSE_KEY; empty uses the key set from the dashboard,
	// if any, else runs as Community.
	Key   string
	Store Store
	Live  core.LiveMachineLister
	// Version is this build's release tag, sent with lease renewals.
	Version string
	// Server is the license server's base URL; empty uses DefaultServer.
	Server string
	// Leases renews leases; nil uses a licenseserver client of Server.
	Leases LeaseServer
	Clock  timex.Clock
	Logger *slog.Logger
}

// Service is the core.License implementation: it samples the live machine
// count once an hour and renews the key's lease. Its in-memory state is
// rebuilt from the Store by Load.
type Service struct {
	envKey  string
	store   Store
	live    core.LiveMachineLister
	version string
	server  string
	leases  LeaseServer
	clock   timex.Clock
	logger  *slog.Logger

	// renewMu serializes lease calls (the hourly loop and the dashboard).
	renewMu sync.Mutex

	mu            sync.Mutex
	key           string // the license key in force; "" without one
	source        string // core.LicenseStatus.KeySource
	settingsKey   string // the key set from the dashboard, stored
	installation  string
	lease         *Key
	rawLease      string
	renewedAt     *time.Time
	renewErr      string
	inUse         bool
	nextRenew     time.Time
	machines      int
	users         int
	expiredLogged bool
	expiringAt    time.Time // when logExpiring last warned
}

var _ core.License = (*Service)(nil)

// New logs one line on the RUNWISP_LICENSE_KEY it was given. Call Load
// before use.
func New(d Deps) *Service {
	logger := d.Logger
	if logger == nil {
		logger = slog.Default()
	}
	s := &Service{
		envKey: strings.TrimSpace(d.Key), store: d.Store, live: d.Live, version: d.Version,
		server: strings.TrimSuffix(cmp.Or(d.Server, DefaultServer), "/"), leases: d.Leases,
		clock: d.Clock, logger: logger,
	}
	if s.leases == nil {
		s.leases = licenseserver.New(s.server)
	}
	if s.envKey != "" {
		s.useKey(s.envKey, "env")
	}
	return s
}

// useKey makes key the one in force, without touching the store. Callers
// hold mu or own s exclusively.
func (s *Service) useKey(key, source string) {
	s.key, s.source = "", source
	s.lease, s.rawLease, s.renewedAt, s.renewErr, s.inUse, s.nextRenew = nil, "", nil, "", false, time.Time{}
	s.expiredLogged = false
	switch {
	case key == "":
		s.source = ""
	case isKey(key):
		s.key = key
	default:
		s.logger.Error("the license key is not valid (keys start with rwlic_), running as Community", "source", source)
	}
}

// inForce is the lease in force, or community; it may have expired.
func (s *Service) inForce() Key {
	if s.lease != nil {
		return *s.lease
	}
	return community
}

// logExpired logs, once, that the lease in force has run out; reports
// whether it has.
func (s *Service) logExpired(now time.Time) bool {
	k := s.inForce()
	if !k.Expired(now) {
		return false
	}
	if !s.expiredLogged {
		s.expiredLogged = true
		end := k.Expires
		if k.LeaseUntil.Before(end) {
			end = k.LeaseUntil
		}
		s.logger.Error("the license has run out, running as Community",
			"licensee", k.Licensee, "expired", end.Format(time.DateOnly))
	}
	return true
}

// expiringNotice is how long before a paid key ends logExpiring starts
// warning; the dashboard banner uses the same 14 days.
const expiringNotice = 14 * 24 * time.Hour

// logExpiring warns at most once a day while a paid key (Early Access has
// its own release-based notice) is within expiringNotice of its end.
// Callers hold mu.
func (s *Service) logExpiring(now time.Time) {
	k := s.inForce()
	if k.Kind == KindCommunity || k.Kind == KindEarlyAccess || k.Expired(now) ||
		k.Expires.Sub(now) > expiringNotice || now.Sub(s.expiringAt) < 24*time.Hour {
		return
	}
	s.expiringAt = now
	s.logger.Warn("the license key expires soon; renew it to keep the licensed features",
		"licensee", k.Licensee, "expires", k.Expires.Format(time.DateOnly))
}

// effective is the lease in force at now: Community once it ran out. Callers
// hold mu.
func (s *Service) effective(now time.Time) Key {
	k := s.inForce()
	if k.Expired(now) {
		return community
	}
	return k
}

// Load restores the stored key and its lease, and the meter from the Store.
// Call it once at boot.
func (s *Service) Load(ctx context.Context) error {
	s.mu.Lock()
	err := s.loadLease(ctx)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	return s.evaluate(ctx)
}

// Run samples bootSample after boot, then at the top of every hour, until ctx
// ends. Sampling on the clock hour rather than an hour after boot means a
// station restarted more often than hourly still records its fleet.
// The key's lease is renewed at boot and then checked on the same hourly
// tick.
func (s *Service) Run(ctx context.Context) error {
	s.renewIfDue(ctx)
	wait := bootSample
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-s.clock.After(wait):
		}
		if err := s.Sample(ctx); err != nil {
			s.logger.Warn("licensing: sample", "err", err)
		}
		s.renewIfDue(ctx)
		wait = untilNextHour(s.clock.Now())
	}
}

func untilNextHour(now time.Time) time.Duration {
	return now.Truncate(time.Hour).Add(time.Hour).Sub(now)
}

// Sample records the live machine count for the current hour and
// re-evaluates the meter.
func (s *Service) Sample(ctx context.Context) error {
	now := s.clock.Now().UTC()
	if err := s.store.RecordLicenseSample(ctx, now.Truncate(time.Hour), len(s.live.LiveMachines()), now.Add(-Window)); err != nil {
		return err
	}
	return s.evaluate(ctx)
}

// evaluate recomputes the meter.
func (s *Service) evaluate(ctx context.Context) error {
	now := s.clock.Now().UTC()
	samples, err := s.store.LicenseSamplesSince(ctx, now.Add(-Window))
	if err != nil {
		return err
	}
	users, err := s.store.CountUsers(ctx)
	if err != nil {
		return err
	}
	machines := percentile95(samples)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.logExpired(now)
	s.logExpiring(now)
	s.machines, s.users = machines, int(users)
	return nil
}

// percentile95 is the nearest-rank 95th percentile of the hourly samples over
// Window. Hours without a sample count as zero, so missing samples only lower
// it, and the 36 busiest hours of the month never count.
func percentile95(samples []int) int {
	n := max(windowHours, len(samples))
	sorted := slices.Sorted(slices.Values(samples))
	rank := (95*n + 99) / 100 // ceil(0.95n), 1-based
	idx := rank - 1 - (n - len(sorted))
	if idx < 0 {
		return 0
	}
	return sorted[idx]
}

// Status reports the license and the meter as of the last evaluation.
func (s *Service) Status() core.LicenseStatus {
	now := s.clock.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	key := s.effective(now)
	st := core.LicenseStatus{
		Kind: key.Kind, Licensee: key.Licensee, Limit: key.Machines, Machines: s.machines,
		Users:     s.users,
		KeySource: s.source, Online: s.key != "", RenewedAt: s.renewedAt, RenewError: s.renewErr, InUseElsewhere: s.inUse,
		Server: s.server,
	}
	if key.Kind != KindCommunity {
		exp := key.Expires
		st.ExpiresAt = &exp
		st.EarlyAccessEndsAt = key.EarlyAccessUntil
	}
	if s.lease != nil {
		until := s.lease.LeaseUntil
		st.LeaseUntil = &until
	}
	return st
}
