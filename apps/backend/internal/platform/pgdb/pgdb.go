// Package pgdb opens station's Postgres handles. Platform tables live in the
// `platform` schema and every org's data in the shared tables of the `org`
// schema, keyed by org_id, all in one database. Both are migrated once at
// boot (Migrate); org handles come from one capped pool (OpenOrg, Opener).
package pgdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/runwisp/station-backend/internal/db/migrate"
)

// Schema names.
const (
	PlatformSchema = "platform"
	OrgSchema      = "org"
)

// ErrPing wraps a failure to reach or log in to the database when a pool
// opens, as opposed to a malformed URL: the first may clear up on its own
// (Postgres still starting), the second never does.
var ErrPing = errors.New("pgdb: ping")

// open builds a *sql.DB over pgx. A non-empty searchPath is sent as a startup
// parameter, so every connection of the pool starts scoped to that schema;
// params adds more startup parameters.
func open(dsn, searchPath string, params map[string]string) (*sql.DB, error) {
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("pgdb: parse database URL: %w", err)
	}
	// pgx prepares and caches every statement, and Postgres may then switch
	// a statement to a generic plan, planned without its arguments. A keyset
	// page reads "(sqlc.arg(after) = '' OR (name, id) > (...))": only a plan
	// that sees the arguments folds that into an index bound, while a generic
	// plan walks the org's rows from the first and filters, the cost of an
	// OFFSET. Every list query relies on this.
	cfg.RuntimeParams["plan_cache_mode"] = "force_custom_plan"
	if searchPath != "" {
		cfg.RuntimeParams["search_path"] = quoteIdent(searchPath)
	}
	for k, v := range params {
		cfg.RuntimeParams[k] = v
	}
	return stdlib.OpenDB(*cfg), nil
}

// OpenPlatform returns a pool scoped to the platform schema.
func OpenPlatform(ctx context.Context, dsn string) (*sql.DB, error) {
	return openPool(ctx, dsn, PlatformSchema, 8)
}

// OpenOrg returns the pool every org handle shares (Opener), scoped to the
// org schema and capped at maxConns connections. With one shared set of
// tables, a connection's catalog cache stays the same size however many orgs
// it serves.
func OpenOrg(ctx context.Context, dsn string, maxConns int) (*sql.DB, error) {
	return openPool(ctx, dsn, OrgSchema, maxConns)
}

func openPool(ctx context.Context, dsn, schema string, maxConns int) (*sql.DB, error) {
	db, err := open(dsn, schema, nil)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(maxConns)
	db.SetMaxIdleConns(max(maxConns/2, 1))
	db.SetConnMaxIdleTime(5 * time.Minute)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("%w: %w", ErrPing, err)
	}
	return db, nil
}

// ScopedDB opens a pool whose every connection starts scoped to schema, for
// tests. The caller closes it.
func ScopedDB(dsn, schema string) (*sql.DB, error) {
	return open(dsn, schema, nil)
}

// migrationParams is set on every migration connection. lock_timeout makes a
// migration that waits on a busy table give up (and retry, see migrate)
// instead of making every later query on that table queue behind it.
// statement_timeout is cleared: a legitimately long step, such as building
// an index concurrently, must not be cut off by a server or role default.
var migrationParams = map[string]string{"lock_timeout": "2s", "statement_timeout": "0"}

// Migrate creates the platform and org schemas if needed and brings both up
// to date. Station runs it once at boot, before opening the pools.
func Migrate(ctx context.Context, dsn string) error {
	for _, m := range []struct {
		schema string
		apply  func(context.Context, *sql.DB) error
	}{
		{PlatformSchema, migrate.Platform},
		{OrgSchema, migrate.Org},
	} {
		if err := migrateSchema(ctx, dsn, m.schema, m.apply); err != nil {
			return err
		}
	}
	return nil
}

func migrateSchema(ctx context.Context, dsn, schema string, apply func(context.Context, *sql.DB) error) error {
	db, err := open(dsn, schema, migrationParams)
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, "CREATE SCHEMA IF NOT EXISTS "+quoteIdent(schema)); err != nil {
		return fmt.Errorf("pgdb: create schema %s: %w", schema, err)
	}
	if err := apply(ctx, db); err != nil {
		return fmt.Errorf("pgdb: migrate %s: %w", schema, err)
	}
	return nil
}

// CheckDatabase refuses a database whose collation or encoding would break
// station's ordering: ULID ids and keyset cursors compare as bytes, which only
// the C collation guarantees, so the database has to be created with it.
func CheckDatabase(ctx context.Context, db *sql.DB) error {
	var collate, encoding string
	err := db.QueryRowContext(ctx,
		`SELECT datcollate, pg_encoding_to_char(encoding) FROM pg_database WHERE datname = current_database()`,
	).Scan(&collate, &encoding)
	if err != nil {
		return fmt.Errorf("pgdb: read database settings: %w", err)
	}
	if (collate != "C" && collate != "POSIX") || encoding != "UTF8" {
		return fmt.Errorf("pgdb: the database has collation %q and encoding %q; station needs C and UTF8: "+
			"create it with `CREATE DATABASE station TEMPLATE template0 LOCALE 'C' ENCODING 'UTF8'`", collate, encoding)
	}
	return nil
}

func quoteIdent(name string) string {
	return pgx.Identifier{name}.Sanitize()
}
