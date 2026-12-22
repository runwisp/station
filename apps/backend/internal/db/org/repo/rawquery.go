package orgrepo

import (
	"context"
	"database/sql"
	"strconv"
	"strings"

	"github.com/runwisp/station-backend/internal/platform/pgdb"
)

// Helpers of the hand-built (not sqlc) queries.

// rawDB is the same counting wrapper the sqlc queries get (see repo.New);
// keeps runwisp_db_queries_total accurate for the raw reads.
func (r *Repo) rawDB() pgdb.CoreDBTX {
	return pgdb.Counting(r.db, pgdb.DBKindOrg, r.orgID, r.reg)
}

// params collects bound arguments and hands out their $N placeholders.
type params struct{ args []any }

func (p *params) add(v any) string {
	p.args = append(p.args, v)
	return "$" + strconv.Itoa(len(p.args))
}

// addAll binds every value and returns the placeholders, comma-separated.
func addAll[T any](p *params, vals []T) string {
	ph := make([]string, len(vals))
	for i, v := range vals {
		ph[i] = p.add(v)
	}
	return strings.Join(ph, ", ")
}

// queryRows runs query and scans every row; no rows is an empty slice.
func queryRows[T any](ctx context.Context, r *Repo, query string, args []any, scan func(*sql.Rows) (T, error)) ([]T, error) {
	rows, err := r.rawDB().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
