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

