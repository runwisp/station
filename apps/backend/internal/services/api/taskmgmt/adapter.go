package taskmgmt

import (
	"context"

	"github.com/runwisp/station-backend/internal/core"
	orgrepo "github.com/runwisp/station-backend/internal/db/org/repo"
	"github.com/runwisp/station-backend/internal/platform/metrics"
)

// Adapter is the production RepoFor: opens a per-org *sql.DB via
// core.OrgDBOpener and wraps it in *repoAdapter (which adds RunInTx on top of
// orgrepo.Repo).
type Adapter struct {
	opener core.OrgDBOpener
	reg    *metrics.Registry
}

// NewAdapter wires taskmgmt to a per-org DB opener. reg may be nil.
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

// repoAdapter embeds *orgrepo.Repo so the bulk of the Repo surface is
// inherited; only RunInTx needs to bridge the closure signature.
type repoAdapter struct {
	*orgrepo.Repo
}

// RunInTx adapts the orgrepo signature to the service-local Repo type.
func (a *repoAdapter) RunInTx(ctx context.Context, fn func(Repo) error) error {
	return a.Repo.RunInTx(ctx, func(tx *orgrepo.Repo) error {
		return fn(&repoAdapter{Repo: tx})
	})
}
