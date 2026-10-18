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
