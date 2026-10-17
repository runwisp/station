// Package migrate is the goose-driven migration runner: it applies the
// platform and org schemas through a single code path.
//
// Hard rule (AGENTS.md): schema lives once in internal/db/schema/{platform,org}/*.sql
// and every migration applies through this package.
//
// The caller passes a handle already scoped to the target Postgres schema
// (its search_path), so goose_db_version lands in that schema too. Nothing
// here creates a schema.
//
// Migrations run while station serves traffic (a restarted instance migrates
// before the old one stops), so none may block writes for long. The handle's
// connections should set lock_timeout (pgdb.Migrate opens them with 2s): a
// migration that cannot get its lock in time fails with lock_not_available
// instead of queueing every writer behind it, and up retries it with backoff.
// The schema-level rules are enforced by safety_test.go.
package migrate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"hash/fnv"
	"io/fs"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"

	"github.com/runwisp/station-backend/internal/db/schema"
)

// Platform applies the platform migrations to db.
func Platform(ctx context.Context, db *sql.DB) error {
	return up(ctx, db, schema.PlatformFS, "platform")
}

// Org applies the org migrations to db.
func Org(ctx context.Context, db *sql.DB) error {
	return up(ctx, db, schema.OrgFS, "org")
}

// lockAttempts bounds the retries of a migration that timed out waiting for a
// table lock (SQLSTATE 55P03).
const lockAttempts = 10

func up(ctx context.Context, db *sql.DB, fsys fs.FS, dir string) error {
	sub, err := fs.Sub(fsys, dir)
	if err != nil {
		return fmt.Errorf("migrate: %s: %w", dir, err)
	}
	// One advisory lock per target schema, so two processes migrating the same
	// schema take turns while different schemas (tests) never wait on each
	// other.
	var current string
	if err := db.QueryRowContext(ctx, `SELECT current_schema()`).Scan(&current); err != nil {
		return fmt.Errorf("migrate: %s: %w", dir, err)
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(dir + "/" + current))
	locker, err := lock.NewPostgresSessionLocker(
		lock.WithLockID(int64(h.Sum64())),
		lock.WithLockTimeout(1, 300), // poll every second, for up to 5 minutes
	)
	if err != nil {
		return fmt.Errorf("migrate: %s: %w", dir, err)
	}
	p, err := goose.NewProvider(goose.DialectPostgres, db, sub, goose.WithSessionLocker(locker))
	if err != nil {
		return fmt.Errorf("migrate: %s: %w", dir, err)
	}
	for attempt := 1; ; attempt++ {
		_, err = p.Up(ctx)
		if err == nil {
			return nil
		}
		if attempt == lockAttempts || !lockTimedOut(err) {
			return fmt.Errorf("migrate: goose up %s: %w", dir, err)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("migrate: goose up %s: %w", dir, err)
		case <-time.After(time.Duration(attempt) * time.Second):
		}
	}
}

// lockTimedOut reports a statement that gave up waiting for a lock
// (lock_timeout): busy tables, worth another try.
func lockTimedOut(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "55P03"
}
