// Package instancemgmt is the installation-wide read behind
// GET /api/v1/instance/orgs and /users: the orgs and users, a page at a
// time, for the installation operator, and the user count GET
// /api/v1/instance reports.
package instancemgmt

import (
	"context"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	orgrepo "github.com/runwisp/station-backend/internal/db/org/repo"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/metrics"
	"github.com/runwisp/station-backend/internal/platform/pagecursor"
)

// Repo is the platform surface the overview reads.
type Repo interface {
	ListInstanceOrganizationPage(ctx context.Context, q, afterName, afterID string, limit int) ([]domain.InstanceOrg, error)
	CountInstanceOrganizations(ctx context.Context, q string, limit int) (int, error)
	ListInstanceUserPage(ctx context.Context, q string, afterAt time.Time, afterID string, limit int) ([]domain.InstanceUser, error)
	CountInstanceUsers(ctx context.Context, q string, limit int) (int, error)
	CountUsers(ctx context.Context) (int64, error)
}

// RunnerCounter counts one org's registered runners.
type RunnerCounter interface {
	RunnerCount(ctx context.Context, orgID string) (int, error)
}

// Runners is the production RunnerCounter over the org tables.
type Runners struct{ orgrepo.Opener }

// NewRunners wires the runner count to a per-org DB opener. reg may be nil.
func NewRunners(opener core.OrgDBOpener, reg *metrics.Registry) Runners {
	return Runners{orgrepo.NewOpener(opener, reg)}
}

// RunnerCount implements RunnerCounter.
func (r Runners) RunnerCount(ctx context.Context, orgID string) (int, error) {
	repo, closeFn, err := r.OpenRepo(ctx, orgID)
	if err != nil {
		return 0, err
	}
	defer closeFn()
	runners, _, err := repo.UsageCounts(ctx)
	return int(runners), err
}

// Service reads the overview.
type Service struct {
	repo    Repo
	runners RunnerCounter
}

// New builds the overview service.
func New(repo Repo, runners RunnerCounter) *Service {
	return &Service{repo: repo, runners: runners}
}

// Orgs reads one page of the active orgs with their member and runner
// counts, by name then id after (afterName, afterID) ("" and "" for the
// first page); q is a substring of the name or id. total is set on the
// first page only.
func (s *Service) Orgs(ctx context.Context, q, afterName, afterID string, limit int) (orgs []domain.InstanceOrg, more bool, total *int, err error) {
	orgs, more, total, err = pagecursor.Read(limit, afterID == "",
		func(limit int) ([]domain.InstanceOrg, error) {
			return s.repo.ListInstanceOrganizationPage(ctx, q, afterName, afterID, limit)
		},
		func(limit int) (int, error) { return s.repo.CountInstanceOrganizations(ctx, q, limit) })
	if err != nil {
		return nil, false, nil, err
	}
	// One org-table query per row of the page, at most the page size.
	for i := range orgs {
		if orgs[i].Runners, err = s.runners.RunnerCount(ctx, orgs[i].ID); err != nil {
			return nil, false, nil, err
		}
	}
	return orgs, more, total, nil
}

// Users reads one page of the users, by sign-up time then id after
// (afterAt, afterID) (afterID "" for the first page); q is a substring of
// the email or name. total is set on the first page only.
func (s *Service) Users(ctx context.Context, q string, afterAt time.Time, afterID string, limit int) ([]domain.InstanceUser, bool, *int, error) {
	return pagecursor.Read(limit, afterID == "",
		func(limit int) ([]domain.InstanceUser, error) {
			return s.repo.ListInstanceUserPage(ctx, q, afterAt, afterID, limit)
		},
		func(limit int) (int, error) { return s.repo.CountInstanceUsers(ctx, q, limit) })
}

// UserCount counts every account on the station.
func (s *Service) UserCount(ctx context.Context) (int, error) {
	n, err := s.repo.CountUsers(ctx)
	return int(n), err
}
