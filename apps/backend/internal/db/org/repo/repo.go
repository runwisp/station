package orgrepo

import (
	"context"
	"database/sql"

	"github.com/runwisp/station-backend/internal/core"
	orgsqlc "github.com/runwisp/station-backend/internal/db/org/sqlc"
	"github.com/runwisp/station-backend/internal/platform/metrics"
	"github.com/runwisp/station-backend/internal/platform/pgdb"
)

// Repo wraps orgsqlc.Queries with intent-revealing, domain-typed methods.
// One Repo per org: the org tables are shared, so every query it runs is
// scoped to orgID.
type Repo struct {
	db    core.OrgDB
	orgID string
	q     *orgsqlc.Queries
	reg   *metrics.Registry
}

// New builds a Repo over the org tables reached through db, scoped to orgID.
//
// Pass nil for reg to skip metrics; otherwise every Exec/Query increments
// runwisp_db_queries_total{db="org"}.
func New(db core.OrgDB, orgID string, reg *metrics.Registry) *Repo {
	dbtx := pgdb.Counting(db, pgdb.DBKindOrg, orgID, reg)
	return &Repo{db: db, orgID: orgID, q: orgsqlc.New(asSQLCDBTX(dbtx)), reg: reg}
}

// WithTx returns a Repo bound to tx. The DB handle is preserved so RunInTx can
// still reach it; Begin* on a tx-bound Repo is unsupported.
func (r *Repo) WithTx(tx *sql.Tx) *Repo {
	dbtx := pgdb.Counting(tx, pgdb.DBKindOrg, r.orgID, r.reg)
	return &Repo{db: r.db, orgID: r.orgID, q: orgsqlc.New(asSQLCDBTX(dbtx)), reg: r.reg}
}

// RunInTx runs fn in a SERIALIZABLE transaction on a tx-bound *Repo and
// commits if fn returns nil. fn must use only the supplied *Repo for any work
// that should be part of the transaction, and may run more than once (see
// pgdb.RunTx).
func (r *Repo) RunInTx(ctx context.Context, fn func(*Repo) error) error {
	return pgdb.RunTx(ctx, r.db, func(tx *sql.Tx) error { return fn(r.WithTx(tx)) })
}

func asSQLCDBTX(c pgdb.CoreDBTX) orgsqlc.DBTX {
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
