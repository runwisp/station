package core

import (
	"context"
	"database/sql"
)

// OrgDB is the handle an OrgDBOpener hands out: the query surface sqlc's DBTX
// needs plus BeginTx. Both *sql.DB and *sql.Conn satisfy it, so an opener can
// return a pooled handle or a single pinned connection.
type OrgDB interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	PrepareContext(ctx context.Context, query string) (*sql.Stmt, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	BeginTx(ctx context.Context, opts *sql.TxOptions) (*sql.Tx, error)
}

// OrgDBOpener returns an OrgDB scoped to a single org along with a release
// func the caller MUST invoke on every code path (typically
// `defer release()`), including the nil-error path. Callers must not close the
// handle themselves; releasing is the opener's concern, so an implementation
// is free to hand out a per-call handle (release closes it) or a shared cached
// one (release is a no-op).
type OrgDBOpener interface {
	Open(ctx context.Context, orgID string) (db OrgDB, release func(), err error)
}

// RepoFor opens an org's repository as R, a use-case package's own narrow
// interface. The closer must be invoked; on error it is a no-op.
type RepoFor[R any] interface {
	Open(ctx context.Context, orgID string) (R, func(), error)
}

// WithRepo runs fn with orgID's repository and releases it.
func WithRepo[R any](ctx context.Context, repos RepoFor[R], orgID string, fn func(R) error) error {
	repo, release, err := repos.Open(ctx, orgID)
	if err != nil {
		return err
	}
	defer release()
	return fn(repo)
}

// Query is WithRepo for an fn that reads a value; T's zero value on error.
func Query[R, T any](ctx context.Context, repos RepoFor[R], orgID string, fn func(R) (T, error)) (T, error) {
	var out T
	err := WithRepo(ctx, repos, orgID, func(repo R) error {
		v, err := fn(repo)
		if err == nil {
			out = v
		}
		return err
	})
	return out, err
}
