// Package checkinmgmt is the api module's check-ins: recording the pings jobs
// outside RunWisp send to the public ping URL, and the dashboard's reads and
// edits. Missed pings are the scheduler's: it acts on the deadlines this
// package stores (checkin_hosts.due_at), woken through the wake index.
package checkinmgmt

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/runwisp/station-backend/internal/core"
	orgrepo "github.com/runwisp/station-backend/internal/db/org/repo"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/metrics"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

// Sentinel errors; handlers map them to HTTP statuses.
var (
	ErrNotFound    = errors.New("checkinmgmt: check-in not found")
	ErrUnknownKey  = errors.New("checkinmgmt: unknown ping key")
	ErrInvalidName = errors.New("checkinmgmt: invalid check-in name")
	ErrInvalidHost = errors.New("checkinmgmt: invalid machine name")
	ErrInvalid     = errors.New("checkinmgmt: invalid settings")
	ErrLimit       = errors.New("checkinmgmt: too many check-ins")
)

const (
	maxCheckIns     = 1000
	maxHostsPerName = 1000
	// oldKeyGrace is how long a rotated-out ping key keeps working.
	oldKeyGrace = 7 * 24 * time.Hour
)

// Repo is the per-org surface checkinmgmt needs.
type Repo interface {
	CreateCheckIn(ctx context.Context, c domain.CheckIn, now time.Time) (bool, error)
	UpdateCheckIn(ctx context.Context, c domain.CheckIn, now time.Time) error
	GetCheckIn(ctx context.Context, name string) (domain.CheckIn, error)
	CheckInsByName(ctx context.Context, names []string) ([]domain.CheckIn, error)
	CountCheckIns(ctx context.Context) (int, error)
	DeleteCheckIn(ctx context.Context, name string) (bool, error)
	CheckInPage(ctx context.Context, f domain.CheckInFilter, after *domain.CheckInRow, limit int, now time.Time) ([]domain.CheckInRow, int, error)
	CheckInMachineCounts(ctx context.Context) (machines, oldKey int, err error)
	SearchCheckInMachines(ctx context.Context, q string, limit int) ([]string, error)
	DownMachines(ctx context.Context, limit int) ([]domain.DownMachine, int, error)

	GetCheckInHost(ctx context.Context, name, host string) (domain.CheckInHost, error)
	CountCheckInHosts(ctx context.Context, name string) (stored, joined, alerted int, err error)
	CheckInHosts(ctx context.Context, names []string) ([]domain.CheckInHost, error)
	SaveCheckInHost(ctx context.Context, h domain.CheckInHost) error
	SettleCheckInTests(ctx context.Context, name string, expire time.Time) ([]string, error)
	RemoveCheckInHosts(ctx context.Context, name string, hosts []string) (int, error)
	AlertedCheckIns(ctx context.Context, name string, hosts []string) ([]string, error)
	DownHosts(ctx context.Context, name string) ([]string, error)
	ClearMachineDown(ctx context.Context, host string) (bool, error)
	ResolveNotifications(ctx context.Context, taskID, runnerID, taskName string, kinds []string, at time.Time) error

	RecordCheckInPing(ctx context.Context, name string, p domain.CheckInPing, slot time.Time, keep int) error
	CheckInPingsPage(ctx context.Context, name string, f domain.CheckInPingFilter, limit int) ([]domain.CheckInPing, error)
	CheckInRunsSince(ctx context.Context, name, host string, from time.Time) ([]domain.CheckInPing, error)

	GetPingKeys(ctx context.Context) (domain.PingKeys, error)
	EnsurePingKey(ctx context.Context, fresh string) (domain.PingKeys, error)
	SetPingKeys(ctx context.Context, k domain.PingKeys) error
	MarkOldPingKey(ctx context.Context) error

	// RunInTx may run fn more than once (a retried serialization failure).
	RunInTx(ctx context.Context, fn func(Repo) error) error
}

// RepoFor opens an org's Repo; the closer must run even on error.
type RepoFor interface {
	Open(ctx context.Context, orgID string) (Repo, func(), error)
}

// Service is the check-ins use-case facade.
type Service struct {
	repos RepoFor
	// notify publishes notification-raised events (the queued publisher).
	notify core.EventPublisher
	wake   *memstate.WakeIndex
	clock  timex.Clock
	logger *slog.Logger
	audit  core.AuditRecorder // nil: not audited
	// pinging holds one *sync.Mutex per org. A whole fleet pings at 03:00
	// sharp, and side by side its transactions would keep failing to serialize.
	// ponytail: one ping at a time per org; lock per check-in if that's slow.
	pinging sync.Map
}

// New wires the service. notify and wake may be nil (tests, gen-openapi).
func New(repos RepoFor, notify core.EventPublisher, wake *memstate.WakeIndex, clock timex.Clock, logger *slog.Logger) *Service {
	if clock == nil {
		clock = timex.System()
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{repos: repos, notify: notify, wake: wake, clock: clock, logger: logger}
}

// SetAudit wires the audit log changes are recorded in.
func (s *Service) SetAudit(a core.AuditRecorder) { s.audit = a }

func (s *Service) record(ctx context.Context, orgID, action, name string) {
	if s.audit != nil {
		s.audit.Record(ctx, orgID, domain.AuditEntry{Action: action, TargetKind: "check_in", TargetID: name, TargetName: name})
	}
}

func (s *Service) withRepo(ctx context.Context, orgID string, fn func(Repo) error) error {
	repo, closeFn, err := s.repos.Open(ctx, orgID)
	defer closeFn()
	if err != nil {
		return err
	}
	return fn(repo)
}

// wakeAt moves the org's scheduler pass up to at, so a new deadline is
// watched from now on.
func (s *Service) wakeAt(ctx context.Context, orgID string, at *time.Time) {
	if s.wake == nil || at == nil {
		return
	}
	if err := s.wake.Bump(ctx, orgID, at.UnixMilli()); err != nil {
		s.logger.Warn("checkinmgmt: wake bump", "orgId", orgID, "err", err)
	}
}

// raise publishes a check-in notification. Delivery (rules, coalescing,
// channels) is the scheduler's.
func (s *Service) raise(ctx context.Context, orgID string, kind domain.NotificationKind, name, detail string, exit *int) {
	if s.notify == nil {
		return
	}
	now := s.clock.Now()
	ev := msg.NotificationRaisedEvent{
		OrgID: orgID, Kind: string(kind), TaskName: name, Detail: detail, ExitCode: exit,
		EventID: ulid.Make().String(), OccurredAt: now.UnixMilli(), FinishedAt: now.UnixMilli(),
	}
	if err := s.notify.Publish(ctx, msg.TopicNotificationRaised(orgID), ev); err != nil {
		s.logger.Warn("checkinmgmt: publish notification", "orgId", orgID, "kind", kind, "err", err)
	}
}

// Adapter opens *orgrepo.Repo as a Repo.
type Adapter struct {
	opener core.OrgDBOpener
	reg    *metrics.Registry
}

// NewAdapter builds the production RepoFor.
func NewAdapter(opener core.OrgDBOpener, reg *metrics.Registry) *Adapter {
	return &Adapter{opener: opener, reg: reg}
}

// Open implements RepoFor.
func (a *Adapter) Open(ctx context.Context, orgID string) (Repo, func(), error) {
	db, release, err := a.opener.Open(ctx, orgID)
	if err != nil {
		return nil, func() {}, err
	}
	return &repoAdapter{Repo: orgrepo.New(db, orgID, a.reg)}, release, nil
}

// repoAdapter bridges RunInTx's closure type; the rest is inherited.
type repoAdapter struct{ *orgrepo.Repo }

func (a *repoAdapter) RunInTx(ctx context.Context, fn func(Repo) error) error {
	return a.Repo.RunInTx(ctx, func(tx *orgrepo.Repo) error { return fn(&repoAdapter{Repo: tx}) })
}
