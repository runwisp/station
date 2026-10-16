package platformrepo

import (
	"context"
	"strings"
	"time"

	platformsqlc "github.com/runwisp/station-backend/internal/db/platform/sqlc"
	"github.com/runwisp/station-backend/internal/domain"
)

// ListInstanceOrganizationPage reads one page of the active orgs with their
// active member counts (Runners left 0: they live in the org tables), by
// name then id after (afterName, afterID) ("" and "" for the first page); q
// is a substring of the name (any case) or id.
func (r *Repo) ListInstanceOrganizationPage(ctx context.Context, q, afterName, afterID string, limit int) ([]domain.InstanceOrg, error) {
	rows, err := r.q.ListInstanceOrganizationPage(ctx, platformsqlc.ListInstanceOrganizationPageParams{Q: strings.ToLower(q), AfterName: afterName, AfterID: afterID, Limit: int64(limit)})
	if err != nil {
		return nil, err
	}
	return mapRowsOK(rows, func(row platformsqlc.ListInstanceOrganizationPageRow) domain.InstanceOrg {
		return domain.InstanceOrg{ID: row.ID, Name: row.Name, CreatedAt: nullableEpochMS(row.CreatedAt), Members: int(row.MemberCount)}
	}), nil
}

// CountInstanceOrganizations counts the orgs ListInstanceOrganizationPage
// would list, up to limit.
func (r *Repo) CountInstanceOrganizations(ctx context.Context, q string, limit int) (int, error) {
	n, err := r.q.CountInstanceOrganizations(ctx, platformsqlc.CountInstanceOrganizationsParams{Q: strings.ToLower(q), Limit: int64(limit)})
	return int(n), err
}

// CountInstanceUsers counts the users ListInstanceUserPage would list, up to
// limit.
func (r *Repo) CountInstanceUsers(ctx context.Context, q string, limit int) (int, error) {
	n, err := r.q.CountInstanceUsers(ctx, platformsqlc.CountInstanceUsersParams{Q: strings.ToLower(q), Limit: int64(limit)})
	return int(n), err
}
