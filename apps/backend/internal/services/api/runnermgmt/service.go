// Package runnermgmt implements the api module's runner + runner-token
// use-cases. Every operation is scoped to a single org; the per-org DB is
// opened on demand via the RepoFor adapter and closed after each request.
//
// Hard rule 1 (AGENTS.md): handlers under handlers/{runners,runnertokens}
// never import internal/db. They go through the Repo interface defined here,
// satisfied by orgrepo.For at runtime and a map-backed fake in tests.
package runnermgmt

import (
	"context"
	"errors"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/logobject"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/secretbox"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

// Sentinel errors returned by runnermgmt operations. Handlers map them to
// HTTP status codes; tests assert via errors.Is.
var (
	ErrRunnerNotFound       = errors.New("runnermgmt: runner not found")
	ErrTokenNotFound        = errors.New("runnermgmt: runner token not found")
	ErrInvalidExpiresInDays = errors.New("runnermgmt: invalid expiresInDays")
	ErrRunnerAlreadyExists  = errors.New("runnermgmt: runner already exists")
	ErrRunnerLimit          = errors.New("runnermgmt: too many runners")
	ErrTokenLimit           = errors.New("runnermgmt: too many runner tokens")
	ErrInvalidEnv           = errors.New("runnermgmt: invalid env")
)

// Bounds on an org's runners and on one runner's unexpired tokens, far above
// any real fleet, so one org can't crowd out the others.
const (
	maxOrgRunners   = 5_000
	maxRunnerTokens = 100
)

// Repo is the per-org-DB surface runnermgmt depends on. Tests substitute a
// map-backed fake; production opens *orgrepo.Repo via orgrepo.For.
type Repo interface {
	InsertRunner(ctx context.Context, r domain.Runner) (domain.Runner, error)
	UpdateRunner(ctx context.Context, r domain.Runner) (domain.Runner, error)
	// RewindQueuedByRunner makes the runner's slot-waiting pending executions
	// due now, so a concurrency edit takes effect without waiting out the
	// scheduler's queue fallback.
	RewindQueuedByRunner(ctx context.Context, runnerID string, now time.Time) error
	GetRunnerByID(ctx context.Context, id string) (domain.Runner, error)
	ListRunnerPage(ctx context.Context, f domain.RunnerListFilter) ([]domain.Runner, error)
	CountRunners(ctx context.Context, f domain.RunnerListFilter, limit int) (int, error)
	RunnerTaskCounts(ctx context.Context, runnerID string) (domain.RunnerTaskCounts, error)
	DeleteRunner(ctx context.Context, id string) error
	ListLogPathsByRunner(ctx context.Context, runnerID string) ([]string, error)

	InsertRunnerToken(ctx context.Context, t domain.RunnerToken) (domain.RunnerToken, error)
	ListRunnerTokensByRunnerID(ctx context.Context, runnerID string) ([]domain.RunnerToken, error)
	ListRunnerTokenPage(ctx context.Context, runnerID string, after *domain.RunnerPageKey, limit int) ([]domain.RunnerToken, error)
	CountRunnerTokens(ctx context.Context, runnerID string, liveAt time.Time, limit int) (int, error)
	DeleteExpiredRunnerTokens(ctx context.Context, runnerID string, now time.Time) error
	DeleteOtherRunnerTokens(ctx context.Context, runnerID, keep string) ([]domain.RunnerToken, error)
	// ListRunnerTokenExpiries maps each of runnerIDs to when its first token
	// still valid at now expires.
	ListRunnerTokenExpiries(ctx context.Context, runnerIDs []string, now time.Time) (map[string]time.Time, error)
	DeleteRunnerToken(ctx context.Context, runnerID, hash string) error

	ListRunnerConnectionPage(ctx context.Context, runnerID string, openOnly bool, after *domain.RunnerPageKey, limit int) ([]domain.RunnerConnection, error)
	CountRunnerConnections(ctx context.Context, runnerID string, openOnly bool, limit int) (int, error)
	MarkRunnerConnectionDisconnected(ctx context.Context, connectionID string, at time.Time, reason string) error
	CountActiveByConnection(ctx context.Context, runnerID string) (map[string]int, error)
	ListExecutionsByRunnerID(ctx context.Context, runnerID string, f domain.ExecutionListFilter) ([]domain.Execution, error)
	CountExecutionsFiltered(ctx context.Context, f domain.ExecutionListFilter, limit int) (int, error)
}

// RepoFor opens a Repo bound to a single org. The closer must be invoked even
// if the caller errors out.
type RepoFor interface {
	Open(ctx context.Context, orgID string) (Repo, func(), error)
}

// Service is the runnermgmt use-case façade.
//
// live is core.LiveConnectionLister: the live-connections endpoint reads from
// it ONLY, never the org DB (live state lives in the registry, the DB holds
// the persisted audit). nil is tolerated (gen-openapi / minimal tests).
//
// systemStats is core.SystemStatsReader: the per-runner system-metrics endpoint
// reads the latest heartbeat snapshot from it (the live registry only, same cost
// rule). nil is tolerated and reports "no snapshot".
type Service struct {
	repo        RepoFor
	publisher   core.EventPublisher
	live        core.LiveConnectionLister
	systemStats core.SystemStatsReader
	authCache   *memstate.RunnerAuthCache
	wake        *memstate.WakeIndex
	clock       timex.Clock
	audit       core.AuditRecorder // nil: changes are not audited (see SetAudit)
	archives    logobject.ArchiveDeleter
	fleet       core.FleetReader // nil: no runner reads as online (see SetFleet)
	tokenKeys   *secretbox.Box   // seals minted token keys; nil refuses to mint (see SetTokenKeys)
	secrets     *secretbox.Box   // seals runner secrets; nil refuses a secret value (see SetSecrets)
}

// New constructs a Service. live, systemStats and authCache may be nil: the
// live-connections endpoint then returns an empty list, the system-metrics
// endpoint reports no snapshot, and token revocation / runner deletion skip
// cache invalidation (cached decisions then age out via the auth cache's own
// TTL instead of being purged immediately). wake may be nil too: a runner
// concurrency edit then waits for the scheduler's own next pass.
func New(repo RepoFor, publisher core.EventPublisher, live core.LiveConnectionLister, systemStats core.SystemStatsReader, authCache *memstate.RunnerAuthCache, wake *memstate.WakeIndex, clock timex.Clock) *Service {
	return &Service{repo: repo, publisher: publisher, live: live, systemStats: systemStats, authCache: authCache, wake: wake, clock: clock}
}

// invalidateAuthCache best-effort purges the positive-auth cache entries for
// the given token hashes so a revocation / deletion takes effect immediately
// rather than waiting for the TTL. A nil cache or an error is non-fatal: the
// DB is already the source of truth and entries expire on their own.
func (s *Service) invalidateAuthCache(ctx context.Context, hashes ...string) {
	if s.authCache == nil {
		return
	}
	for _, h := range hashes {
		if h == "" {
			continue
		}
		_ = s.authCache.Del(ctx, h)
	}
}

// withRepo opens a per-org Repo, runs fn, then closes the underlying handle.
func (s *Service) withRepo(ctx context.Context, orgID string, fn func(Repo) error) error {
	repo, closeFn, err := s.repo.Open(ctx, orgID)
	if err != nil {
		return err
	}
	defer closeFn()
	return fn(repo)
}

// mapRunnerNotFound translates core.ErrNotFound into the runnermgmt sentinel.
func mapRunnerNotFound(err error) error {
	if errors.Is(err, core.ErrNotFound) {
		return ErrRunnerNotFound
	}
	return err
}
