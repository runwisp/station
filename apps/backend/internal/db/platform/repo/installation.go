package platformrepo

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"

	"github.com/runwisp/station-backend/internal/platform/ptr"

	platformsqlc "github.com/runwisp/station-backend/internal/db/platform/sqlc"
)

// InstallationID returns this installation's random ID, minting it on the
// first call. Reading first keeps the daily steady state to one SELECT. The
// insert is ON CONFLICT DO NOTHING followed by a re-read, so concurrent first
// callers all return the row that won.
func (r *Repo) InstallationID(ctx context.Context) (string, error) {
	id, err := r.q.GetInstallationID(ctx)
	if !errors.Is(err, sql.ErrNoRows) {
		return id, err
	}
	if err := r.q.InsertInstallationID(ctx, rand.Text()); err != nil {
		return "", err
	}
	return r.q.GetInstallationID(ctx)
}

// DashURL returns the stored dashboard origin; "" when none was learned yet.
func (r *Repo) DashURL(ctx context.Context) (string, error) {
	url, err := r.q.GetDashURL(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return url, err
}

// SetDashURL stores the dashboard origin, minting the installation row (and
// its ID) if the update check hasn't yet.
func (r *Repo) SetDashURL(ctx context.Context, url string) error {
	return r.q.SetDashURL(ctx, platformsqlc.SetDashURLParams{ID: rand.Text(), DashUrl: url})
}

// InstallationOperator returns the ID of the account that claimed the setup;
// "" when none (no account yet, or the operator's account was deleted).
func (r *Repo) InstallationOperator(ctx context.Context) (string, error) {
	id, err := r.q.GetInstallationOperator(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return ptr.Deref(id), err
}

// SetInstallationOperator makes userID the operator, whoever was before.
func (r *Repo) SetInstallationOperator(ctx context.Context, userID string) error {
	return r.q.SetInstallationOperator(ctx, platformsqlc.SetInstallationOperatorParams{ID: rand.Text(), OperatorUserID: &userID})
}
