package platformrepo

import (
	"context"
	"database/sql"

	platformsqlc "github.com/runwisp/station-backend/internal/db/platform/sqlc"
	"github.com/runwisp/station-backend/internal/platform/metrics"
	"github.com/runwisp/station-backend/internal/platform/pgdb"
)

// Repo wraps platformsqlc.Queries with intent-revealing, domain-typed
// methods. Construct with New(*sql.DB); use WithTx(*sql.Tx) for unit-of-work
// scopes (e.g. signup creates the user + initial member in one transaction).
type Repo struct {
	db  *sql.DB
	q   *platformsqlc.Queries
	reg *metrics.Registry
}

// New builds a Repo backed by the given pooled platform DB handle.
//
// Pass nil for reg to skip metrics; otherwise every Exec/Query routed
// through the underlying *sql.DB increments runwisp_db_queries_total
// {db="platform"}.
func New(db *sql.DB, reg *metrics.Registry) *Repo {
	dbtx := pgdb.Counting(db, pgdb.DBKindPlatform, "", reg)
	return &Repo{db: db, q: platformsqlc.New(asSQLCDBTX(dbtx)), reg: reg}
}

// WithTx returns a Repo bound to tx. The returned Repo shares no state with
// the receiver beyond the underlying queries: safe to discard after the
// transaction commits or rolls back. The DB handle is preserved so nested
// helpers can still reach it; Begin* on a tx-bound Repo is unsupported.
func (r *Repo) WithTx(tx *sql.Tx) *Repo {
	dbtx := pgdb.Counting(tx, pgdb.DBKindPlatform, "", r.reg)
	return &Repo{db: r.db, q: platformsqlc.New(asSQLCDBTX(dbtx)), reg: r.reg}
}

// RunInTx runs fn in a SERIALIZABLE transaction on a tx-bound *Repo and
// commits if fn returns nil. fn must use only the supplied *Repo for any work
// that should be part of the transaction, and may run more than once (see
// pgdb.RunTx).
func (r *Repo) RunInTx(ctx context.Context, fn func(*Repo) error) error {
	return pgdb.RunTx(ctx, r.db, func(tx *sql.Tx) error { return fn(r.WithTx(tx)) })
}

// asSQLCDBTX is a thin shim that lets a pgdb.CoreDBTX satisfy
// platformsqlc.DBTX. The two interfaces are structurally identical;
// the shim keeps pgdb from importing the sqlc-generated package.
func asSQLCDBTX(c pgdb.CoreDBTX) platformsqlc.DBTX {
	return c
}

// mapRows converts a slice of sqlc rows into domain values with conv,
// stopping at the first conversion error.
func mapRows[R, D any](rows []R, conv func(R) (D, error)) ([]D, error) {
	out := make([]D, 0, len(rows))
	for _, row := range rows {
		d, err := conv(row)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, nil
}

// mapRowsOK is mapRows for converters that cannot fail.
func mapRowsOK[R, D any](rows []R, conv func(R) D) []D {
	out := make([]D, 0, len(rows))
	for _, row := range rows {
		out = append(out, conv(row))
	}
	return out
}
