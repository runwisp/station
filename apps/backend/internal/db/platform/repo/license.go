package platformrepo

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"time"

	"github.com/runwisp/station-backend/internal/platform/ptr"

	"github.com/runwisp/station-backend/internal/core"
	platformsqlc "github.com/runwisp/station-backend/internal/db/platform/sqlc"
)

// RecordLicenseSample stores the hour's machine count and drops samples
// older than cutoff.
func (r *Repo) RecordLicenseSample(ctx context.Context, hour time.Time, machines int, cutoff time.Time) error {
	if err := r.q.UpsertLicenseSample(ctx, platformsqlc.UpsertLicenseSampleParams{
		Hour: hour.UnixMilli(), Machines: int32(machines),
	}); err != nil {
		return err
	}
	return r.q.DeleteLicenseSamplesBefore(ctx, cutoff.UnixMilli())
}

// LicenseSamplesSince returns the hourly machine counts sampled since since.
func (r *Repo) LicenseSamplesSince(ctx context.Context, since time.Time) ([]int, error) {
	rows, err := r.q.ListLicenseSamplesSince(ctx, since.UnixMilli())
	if err != nil {
		return nil, err
	}
	out := make([]int, len(rows))
	for i, n := range rows {
		out[i] = int(n)
	}
	return out, nil
}

// LicenseLease returns the stored license key and lease; zero when none.
func (r *Repo) LicenseLease(ctx context.Context) (core.LicenseLease, error) {
	row, err := r.q.GetLicenseLease(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return core.LicenseLease{}, nil
	}
	if err != nil {
		return core.LicenseLease{}, err
	}
	return core.LicenseLease{
		Key: ptr.Deref(row.LicenseKey), Lease: ptr.Deref(row.LicenseLease),
		RenewedAt: nullableEpochMS(row.LicenseRenewedAt), Error: ptr.Deref(row.LicenseError),
	}, nil
}

// SetLicenseLease replaces the stored license key and lease.
func (r *Repo) SetLicenseLease(ctx context.Context, l core.LicenseLease) error {
	return r.q.SetLicenseLease(ctx, platformsqlc.SetLicenseLeaseParams{
		ID: rand.Text(), LicenseKey: ptr.NilIfZero(l.Key), LicenseLease: ptr.NilIfZero(l.Lease),
		LicenseRenewedAt: nullableTimeToEpochMS(l.RenewedAt), LicenseError: ptr.NilIfZero(l.Error),
	})
}
