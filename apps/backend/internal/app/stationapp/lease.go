package stationapp

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	platformsqlc "github.com/runwisp/station-backend/internal/db/platform/sqlc"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

// leaseTTL is how long a station's claim outlives its last renewal. Renewals
// run every leaseTTL/3, a liveness write rather than a polling read.
const leaseTTL = 30 * time.Second

// instanceLease keeps a second station off the same database. Two would each
// run a scheduler and dispatch the same executions, and split daemons across
// two in-memory connection registries.
type instanceLease struct {
	q      *platformsqlc.Queries
	clock  timex.Clock
	holder string
	logger *slog.Logger
}

func newInstanceLease(db *sql.DB, clock timex.Clock, logger *slog.Logger) *instanceLease {
	host, _ := os.Hostname()
	return &instanceLease{
		q:      platformsqlc.New(db),
		clock:  clock,
		holder: fmt.Sprintf("%s pid %d (%s)", host, os.Getpid(), rand.Text()[:6]),
		logger: logger,
	}
}

// claim takes or renews the lease; false while another holder's is live.
func (l *instanceLease) claim(ctx context.Context) (bool, error) {
	now := l.clock.Now()
	expires := now.Add(leaseTTL).UnixMilli()
	n, err := l.q.RenewInstanceLease(ctx, platformsqlc.RenewInstanceLeaseParams{
		Holder: l.holder, ExpiresAt: expires, Now: now.UnixMilli(),
	})
	if err != nil || n > 0 {
		return n > 0, err
	}
	n, err = l.q.InsertInstanceLease(ctx, platformsqlc.InsertInstanceLeaseParams{Holder: l.holder, ExpiresAt: expires})
	return n > 0, err
}

// acquire waits a little over one TTL for the lease: long enough for the lease
// of a predecessor that died without releasing it (a crash, a container
// restart) to run out, short enough to fail fast beside a live station.
func (l *instanceLease) acquire(ctx context.Context) error {
	deadline := l.clock.Now().Add(leaseTTL + leaseTTL/3)
	for {
		ok, err := l.claim(ctx)
		if err != nil {
			return fmt.Errorf("instance lease: %w", err)
		}
		if ok {
			return nil
		}
		cur, err := l.q.GetInstanceLease(ctx)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("instance lease: %w", err)
		}
		if l.clock.Now().After(deadline) {
			return fmt.Errorf("another station (%s) is running against this database; run one station per database", cur.Holder)
		}
		l.logger.Warn("another station holds the instance lease; waiting for it to expire",
			"holder", cur.Holder, "expiresAt", time.UnixMilli(cur.ExpiresAt))
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-l.clock.After(leaseTTL / 6):
		}
	}
}

// keep renews the lease until ctx ends. It fails only when another station
// has taken the lease over, i.e. this process stalled past the TTL. Renewal
// errors are retried: while the database is unreachable nobody else can take
// the lease either.
func (l *instanceLease) keep(ctx context.Context) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-l.clock.After(leaseTTL / 3):
		}
		ok, err := l.claim(ctx)
		switch {
		case err != nil && ctx.Err() == nil:
			l.logger.Warn("renewing the instance lease failed", "err", err)
		case err == nil && !ok:
			return errors.New("another station took over the instance lease")
		}
	}
}

// release frees the lease so a successor starts without waiting out the TTL.
func (l *instanceLease) release() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := l.q.ReleaseInstanceLease(ctx, l.holder); err != nil {
		l.logger.Warn("releasing the instance lease failed", "err", err)
	}
}
