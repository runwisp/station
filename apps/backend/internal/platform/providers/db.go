package providers

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/platform/config"
	"github.com/runwisp/station-backend/internal/platform/pgdb"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

// Database is station's Postgres: the platform pool and the org opener and
// provisioner.
type Database struct {
	Platform    *sql.DB
	Opener      core.OrgDBOpener
	Provisioner core.OrgProvisioner

	orgPool *sql.DB
}

// OpenDatabase connects to RUNWISP_DATABASE_URL, then migrates the platform
// and org schemas. Migrating on boot keeps a fresh install self-initializing.
// ctx bounds startup, including the wait for a database that isn't up yet.
func OpenDatabase(ctx context.Context, cfg config.DatabaseConfig, logger *slog.Logger) (*Database, error) {
	d := &Database{}
	if err := d.open(ctx, cfg.URL, cfg.MaxConns, logger, timex.System()); err != nil {
		_ = d.Close()
		return nil, err
	}
	return d, nil
}

func (d *Database) open(ctx context.Context, dsn string, maxConns int, logger *slog.Logger, clock timex.Clock) error {
	platform, err := waitForDatabase(ctx, clock, logger, func() (*sql.DB, error) { return pgdb.OpenPlatform(ctx, dsn) })
	if err != nil {
		return passwordHint(err)
	}
	d.Platform = platform
	if err := pgdb.CheckDatabase(ctx, platform); err != nil {
		return err
	}
	if err := pgdb.Migrate(ctx, dsn); err != nil {
		return fmt.Errorf("providers: %w", err)
	}
	logger.Info("migrations applied")

	pool, err := pgdb.OpenOrg(ctx, dsn, maxConns)
	if err != nil {
		return err
	}
	d.orgPool = pool
	d.Opener = pgdb.NewOpener(pool)
	d.Provisioner = pgdb.Provisioner{}
	return nil
}

// waitForDatabase retries open while the database can't be reached or
// refuses the login, until ctx ends. Postgres started next to the station
// (compose) may still be initializing. A refused password won't fix itself,
// but it is retried too: podman restarts a station that exits at once with
// no backoff, burying the cause in identical lines several times a second.
// Any other error (a malformed URL) fails at once.
func waitForDatabase(ctx context.Context, clock timex.Clock, logger *slog.Logger, open func() (*sql.DB, error)) (*sql.DB, error) {
	delay := time.Second
	for {
		db, err := open()
		if err == nil || !errors.Is(err, pgdb.ErrPing) {
			return db, err
		}
		logger.Warn("waiting for the database", "retryIn", delay, "err", passwordHint(err))
		select {
		case <-ctx.Done():
			return nil, err
		case <-clock.After(delay):
		}
		delay = min(delay*2, 10*time.Second)
	}
}

// passwordHint explains a refused password: with the bundled compose.yml
// the usual cause is a Postgres volume created with an earlier password.
func passwordHint(err error) error {
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "28P01" {
		return fmt.Errorf("%w; Postgres refused the password in RUNWISP_DATABASE_URL. "+
			"Its data directory keeps the password it was first created with, "+
			"so a regenerated password doesn't reach an existing volume (see Troubleshooting in the docs)", err)
	}
	return err
}

// Close closes the pools.
func (d *Database) Close() error {
	var errs []error
	if d.orgPool != nil {
		errs = append(errs, d.orgPool.Close())
	}
	if d.Platform != nil {
		errs = append(errs, d.Platform.Close())
	}
	return errors.Join(errs...)
}
