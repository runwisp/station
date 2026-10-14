package pgdb

import (
	"context"
	"database/sql"
	"time"

	"github.com/runwisp/station-backend/internal/platform/metrics"
)

// DBKind labels which logical database is being queried.
type DBKind string

const (
	DBKindPlatform DBKind = "platform"
	DBKindOrg      DBKind = "org"
)

// CoreDBTX is the subset of *sql.DB / *sql.Conn / *sql.Tx that sqlc-generated
// DBTX requires. Reproduced here so pgdb doesn't have to import the generated
// packages.
type CoreDBTX interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	PrepareContext(ctx context.Context, query string) (*sql.Stmt, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Counting wraps inner so every DBTX call increments
// runwisp_db_queries_total{db=<kind>,result=<ok|error>}, and reports its
// duration to reg.OrgDBTime when org is set. nil reg is a pass-through
// (returns inner unchanged).
func Counting(inner CoreDBTX, kind DBKind, org string, reg *metrics.Registry) CoreDBTX {
	if reg == nil {
		return inner
	}
	return &countingDBTX{inner: inner, kind: kind, org: org, reg: reg}
}

type countingDBTX struct {
	inner CoreDBTX
	kind  DBKind
	org   string
	reg   *metrics.Registry
}

// done records one call that started at start. The time is up to the first
// response, not to the last row scanned, which for these small queries is
// nearly all of it.
func (c *countingDBTX) done(start time.Time, ok bool) {
	c.reg.DBQueries.WithLabelValues(string(c.kind), metrics.Result(ok)).Inc()
	if c.org != "" && c.reg.OrgDBTime != nil {
		c.reg.OrgDBTime(c.org, time.Since(start))
	}
}

func (c *countingDBTX) ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error) {
	start := time.Now()
	res, err := c.inner.ExecContext(ctx, q, args...)
	c.done(start, err == nil)
	return res, err
}

func (c *countingDBTX) PrepareContext(ctx context.Context, q string) (*sql.Stmt, error) {
	start := time.Now()
	stmt, err := c.inner.PrepareContext(ctx, q)
	c.done(start, err == nil)
	return stmt, err
}

func (c *countingDBTX) QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	start := time.Now()
	rows, err := c.inner.QueryContext(ctx, q, args...)
	c.done(start, err == nil)
	return rows, err
}

func (c *countingDBTX) QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row {
	start := time.Now()
	row := c.inner.QueryRowContext(ctx, q, args...)
	// QueryRowContext defers errors to Scan; we count it as ok at issue time
	// (any Scan error will surface elsewhere in the call site).
	c.done(start, true)
	return row
}
