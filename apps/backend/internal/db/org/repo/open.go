package orgrepo

import (
	"context"
	"fmt"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/platform/metrics"
)

// For is the production RepoFor of a use-case package: it opens orgID's *Repo
// and hands it out as T, the package's narrow repo interface.
type For[T any] struct {
	opener core.OrgDBOpener
	reg    *metrics.Registry
	as     func(*Repo) T
}

// NewFor captures the opener + registry. T is an interface *Repo implements,
// directly or through InTx, or *Repo itself. Go can't constrain T to that, so
// it is checked once here, panicking on a wiring mistake. reg may be nil.
func NewFor[T any](opener core.OrgDBOpener, reg *metrics.Registry) For[T] {
	as := func(r *Repo) T { return any(r).(T) }
	if _, ok := any((*Repo)(nil)).(T); !ok {
		if _, ok := any(InTx[T]{}).(T); !ok {
			var zero T
			panic(fmt.Sprintf("orgrepo: *Repo does not implement %T", &zero))
		}
		as = func(r *Repo) T { return any(InTx[T]{r}).(T) }
	}
	return For[T]{opener: opener, reg: reg, as: as}
}

// Open opens orgID's *Repo as T. The closer MUST be invoked; on error it is a
// no-op.
func (f For[T]) Open(ctx context.Context, orgID string) (T, func(), error) {
	db, release, err := f.opener.Open(ctx, orgID)
	if err != nil {
		var zero T
		return zero, func() {}, err
	}
	return f.as(New(db, orgID, f.reg)), release, nil
}

// InTx is a *Repo whose RunInTx hands its closure T instead of *Repo, for a T
// that has RunInTx(ctx, func(T) error) itself.
type InTx[T any] struct{ *Repo }

// RunInTx runs fn in one transaction.
func (r InTx[T]) RunInTx(ctx context.Context, fn func(T) error) error {
	return r.Repo.RunInTx(ctx, func(tx *Repo) error { return fn(any(InTx[T]{tx}).(T)) })
}
