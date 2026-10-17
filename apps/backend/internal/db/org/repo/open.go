package orgrepo

import (
	"context"
	"fmt"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/platform/metrics"
)

// Open opens orgID's DB handle via opener and wraps it in a *Repo scoped to
// orgID. The returned closer drops the underlying handle and MUST be invoked
// by the caller, including on a nil-error path. On error it is a safe no-op.
// reg may be nil to skip query metrics.
func Open(ctx context.Context, opener core.OrgDBOpener, reg *metrics.Registry, orgID string) (*Repo, func(), error) {
	db, release, err := opener.Open(ctx, orgID)
	if err != nil {
		return nil, func() {}, err
	}
	return New(db, orgID, reg), release, nil
}

// Opener binds a per-org DB opener + metrics registry for packages that wrap
// the opened *Repo in their own methods.
type Opener struct {
	opener core.OrgDBOpener
	reg    *metrics.Registry
}

// NewOpener captures the opener + registry. reg may be nil.
func NewOpener(opener core.OrgDBOpener, reg *metrics.Registry) Opener {
	return Opener{opener: opener, reg: reg}
}

// OpenRepo opens the per-org DB and returns the *Repo plus its close hook.
func (o Opener) OpenRepo(ctx context.Context, orgID string) (*Repo, func(), error) {
	return Open(ctx, o.opener, o.reg, orgID)
}

// For is the production RepoFor of a use-case package: it opens orgID's *Repo
// and hands it out as T, the package's narrow repo interface.
type For[T any] struct{ o Opener }

// NewFor captures the opener + registry. Go can't constrain T to "an
// interface *Repo implements", so it checks that once here and panics on a
// wiring mistake. reg may be nil.
func NewFor[T any](opener core.OrgDBOpener, reg *metrics.Registry) For[T] {
	if _, ok := any((*Repo)(nil)).(T); !ok {
		var zero T
		panic(fmt.Sprintf("orgrepo: *Repo does not implement %T", &zero))
	}
	return For[T]{NewOpener(opener, reg)}
}

// Open opens orgID's *Repo as T. The closer MUST be invoked, even on error.
func (f For[T]) Open(ctx context.Context, orgID string) (T, func(), error) {
	r, release, err := f.o.OpenRepo(ctx, orgID)
	if err != nil {
		var zero T
		return zero, release, err
	}
	return any(r).(T), release, nil
}
