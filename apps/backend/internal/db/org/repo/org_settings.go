package orgrepo

import (
	"context"
	"database/sql"
	"errors"

	"github.com/runwisp/station-backend/internal/platform/ptr"

	orgsqlc "github.com/runwisp/station-backend/internal/db/org/sqlc"
	"github.com/runwisp/station-backend/internal/domain"
)

// GetOrgLogStorage returns the org's log storage mode, "" when the org never
// picked one (the deployment default applies).
func (r *Repo) GetOrgLogStorage(ctx context.Context) (domain.LogStorage, error) {
	v, err := r.q.GetOrgLogStorage(ctx, r.orgID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return domain.LogStorage(ptr.Deref(v)), nil
}

// SetOrgLogStorage stores the org's log storage mode; "" resets it to the
// deployment default.
func (r *Repo) SetOrgLogStorage(ctx context.Context, mode domain.LogStorage) error {
	return r.q.SetOrgLogStorage(ctx, orgsqlc.SetOrgLogStorageParams{OrgID: r.orgID, LogStorage: ptr.NilIfZero(string(mode))})
}

// GetOrgRetention returns the org's retention overrides; a nil field (or no
// settings row) means the station default applies.
func (r *Repo) GetOrgRetention(ctx context.Context) (domain.OrgRetention, error) {
	row, err := r.q.GetOrgRetention(ctx, r.orgID)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.OrgRetention{}, nil
	}
	if err != nil {
		return domain.OrgRetention{}, err
	}
	return domain.OrgRetention{Runs: nullableInt64ToInt(row.RetentionRuns), AuditDays: nullableInt64ToInt(row.AuditRetentionDays)}, nil
}

// SetOrgRetention stores the org's retention overrides; a nil field resets
// that knob to the station default.
func (r *Repo) SetOrgRetention(ctx context.Context, v domain.OrgRetention) error {
	return r.q.SetOrgRetention(ctx, orgsqlc.SetOrgRetentionParams{
		OrgID:              r.orgID,
		RetentionRuns:      nullableIntToInt64(v.Runs),
		AuditRetentionDays: nullableIntToInt64(v.AuditDays),
	})
}
