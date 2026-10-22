// Package auditlog is the api module's audit log: Record, called by the
// management services after a change commits, and the paged read behind
// GET /api/v1/orgs/{orgId}/audit-events.
package auditlog

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/httpx"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

// MaxPageSize caps one audit log page.
const MaxPageSize = 200

// recordTimeout bounds one audit write. It runs detached from the request's
// cancellation: the change it records has already committed.
const recordTimeout = 5 * time.Second

// ErrUnlicensed is List refusing to read without a license in force.
var ErrUnlicensed = errors.New("auditlog: needs a license")

// Repo is the per-org surface the audit log needs.
type Repo interface {
	InsertAuditEvent(ctx context.Context, e domain.AuditEvent, purgeBefore time.Time) error
	ListAuditEvents(ctx context.Context, f domain.AuditEventFilter) ([]domain.AuditEvent, error)
	GetOrgRetention(ctx context.Context) (domain.OrgRetention, error)
}

// RepoFor opens a Repo bound to one org. The closer must be invoked.
type RepoFor interface {
	Open(ctx context.Context, orgID string) (Repo, func(), error)
}

// Service records and lists audit events. It implements core.AuditRecorder.
type Service struct {
	repos     RepoFor
	license   core.License
	retention time.Duration
	clock     timex.Clock
	logger    *slog.Logger
}

// New builds the audit log. retention is how long events are kept (0: for
// good) unless the org overrides it; each write deletes the org's events
// older than that. The audit log is a licensed feature: without a license in
// force (license nil or Community) nothing is recorded and List refuses.
func New(repos RepoFor, license core.License, retention time.Duration, clock timex.Clock, logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{repos: repos, license: license, retention: retention, clock: clock, logger: logger}
}

// on reports whether the license in force unlocks the audit log.
func (s *Service) on() bool {
	return s.license != nil && s.license.Status().Has(core.GrantAuditLog)
}

var _ core.AuditRecorder = (*Service)(nil)

// Record stores e with the actor of ctx's session and the request's client
// IP; without a license it stores nothing. Best-effort: a failure is
// logged, never returned.
func (s *Service) Record(ctx context.Context, orgID string, e domain.AuditEntry) {
	if !s.on() {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordTimeout)
	defer cancel()
	now := s.clock.Now().UTC()
	ev := domain.AuditEvent{ID: ulid.Make().String(), At: now, AuditEntry: e}
	var tokenID string
	ev.ActorUserID, ev.ActorKind, tokenID = Actor(ctx)
	if ev.ActorKind != domain.AuditActorSystem {
		ev.ActorIP = httpx.ClientIP(ctx)
	}
	if tokenID != "" {
		details := map[string]any{"apiTokenId": tokenID}
		maps.Copy(details, e.Details)
		ev.Details = details
	}
	repo, closeFn, err := s.repos.Open(ctx, orgID)
	if err == nil {
		var purgeBefore time.Time
		if keep := s.retentionFor(ctx, repo); keep > 0 {
			purgeBefore = now.Add(-keep)
		}
		err = repo.InsertAuditEvent(ctx, ev, purgeBefore)
		closeFn()
	}
	if err != nil {
		s.logger.Warn("audit: record failed", "orgId", orgID, "action", e.Action, "err", err)
	}
}

