package providers

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/platform/config"
	"github.com/runwisp/station-backend/internal/platform/pgdb"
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
// ctx bounds startup.
func OpenDatabase(ctx context.Context, cfg config.DatabaseConfig, logger *slog.Logger) (*Database, error) {
	d := &Database{}
	if err := d.open(ctx, cfg.URL, cfg.MaxConns, logger); err != nil {
		_ = d.Close()
		return nil, err
	}
	return d, nil
}

func (d *Database) open(ctx context.Context, dsn string, maxConns int, logger *slog.Logger) error {
	platform, err := pgdb.OpenPlatform(ctx, dsn)
	if err != nil {
		return err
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
