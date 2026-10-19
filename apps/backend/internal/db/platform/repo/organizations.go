package platformrepo

import (
	"context"
	"strings"
	"time"

	platformsqlc "github.com/runwisp/station-backend/internal/db/platform/sqlc"
	"github.com/runwisp/station-backend/internal/domain"
)

// InsertOrganization writes a new organization row. A blank Status defaults to
// active so callers that don't care about the provisioning lifecycle (and the
// pre-status code paths) keep their previous behavior.
func (r *Repo) InsertOrganization(ctx context.Context, org domain.Organization) (domain.Organization, error) {
	status := org.Status
	if status == "" {
		status = domain.OrgActive
	}
	row, err := r.q.InsertOrganization(ctx, platformsqlc.InsertOrganizationParams{
		ID:        org.ID,
		Name:      org.Name,
		Status:    string(status),
		UpdatedAt: timeToEpochMS(org.UpdatedAt),
	})
	if err != nil {
		return domain.Organization{}, err
	}
	return toDomainOrganization(row), nil
}

// GetOrganizationByID fetches an organization by primary key.
func (r *Repo) GetOrganizationByID(ctx context.Context, id string) (domain.Organization, error) {
	row, err := r.q.GetOrganizationByID(ctx, id)
	if err != nil {
		return domain.Organization{}, mapNotFound(err)
	}
	return toDomainOrganization(row), nil
}

// FindProvisioningOrganization fetches a 'provisioning' org named name that
// userID is an active member of (its creator), for CreateOrg to resume.
// Returns core.ErrNotFound when there is none.
func (r *Repo) FindProvisioningOrganization(ctx context.Context, name, userID string) (domain.Organization, error) {
	row, err := r.q.FindProvisioningOrganization(ctx, platformsqlc.FindProvisioningOrganizationParams{Name: name, UserID: &userID})
	if err != nil {
		return domain.Organization{}, mapNotFound(err)
	}
	return toDomainOrganization(row), nil
}

// SetOrganizationStatus flips an org's provisioning lifecycle status (e.g.
// provisioning -> active once its schema + migrations + seed succeed).
func (r *Repo) SetOrganizationStatus(ctx context.Context, id string, status domain.OrgStatus, updatedAt time.Time) error {
	return r.q.SetOrganizationStatus(ctx, platformsqlc.SetOrganizationStatusParams{
		ID:        id,
		Status:    string(status),
		UpdatedAt: timeToEpochMS(updatedAt),
	})
}

// UpdateOrganization renames an org and bumps updated_at.
func (r *Repo) UpdateOrganization(ctx context.Context, org domain.Organization) (domain.Organization, error) {
	row, err := r.q.UpdateOrganization(ctx, platformsqlc.UpdateOrganizationParams{
		ID:        org.ID,
		Name:      org.Name,
		UpdatedAt: timeToEpochMS(org.UpdatedAt),
	})
	if err != nil {
		return domain.Organization{}, mapNotFound(err)
	}
	return toDomainOrganization(row), nil
}

// ListUserOrgPage reads one page of the orgs userID is an active member of,
// by name then id, after (afterName, afterID) ("" and "" for the first page);
// q is a substring of the name, any case. Deleted orgs are left out.
func (r *Repo) ListUserOrgPage(ctx context.Context, userID, q, afterName, afterID string, limit int) ([]domain.Organization, error) {
	rows, err := r.q.ListUserOrgPage(ctx, platformsqlc.ListUserOrgPageParams{UserID: userID, Q: strings.ToLower(q), AfterName: afterName, AfterID: afterID, Limit: int64(limit)})
	if err != nil {
		return nil, err
	}
	return mapRowsOK(rows, toDomainOrganization), nil
}

// CountUserOrgs counts the orgs ListUserOrgPage would list, up to limit.
func (r *Repo) CountUserOrgs(ctx context.Context, userID, q string, limit int) (int, error) {
	n, err := r.q.CountUserOrgs(ctx, platformsqlc.CountUserOrgsParams{UserID: userID, Q: strings.ToLower(q), Limit: int64(limit)})
	return int(n), err
}

// ListActiveOrganizationIDs returns the IDs of orgs in 'active' status (those
// with a provisioned, migrated schema). Used by the boot-time wake-index
// seeder and the update check; 'provisioning'/stale rows are intentionally skipped.
func (r *Repo) ListActiveOrganizationIDs(ctx context.Context) ([]string, error) {
	return r.q.ListActiveOrganizationIDs(ctx)
}

// ListOrganizationIDsByStatus returns the IDs of the orgs in status, for
// instance the deleted orgs whose data is still to be purged.
func (r *Repo) ListOrganizationIDsByStatus(ctx context.Context, status domain.OrgStatus) ([]string, error) {
	return r.q.ListOrganizationIDsByStatus(ctx, string(status))
}

// FinishOrganizationDelete ends an org's deletion once its data is purged:
// in one transaction it drops the org's API tokens, members and roles and
// leaves its row as a nameless OrgDeleted tombstone, which keeps the id from
// ever being handed to a new org.
func (r *Repo) FinishOrganizationDelete(ctx context.Context, orgID string, at time.Time) error {
	return r.RunInTx(ctx, func(tx *Repo) error {
		for _, del := range []func(context.Context, string) error{
			tx.q.DeleteAPITokensByOrg, tx.q.DeleteMembersByOrg, tx.q.DeleteRolesByOrg,
		} {
			if err := del(ctx, orgID); err != nil {
				return err
			}
		}
		if _, err := tx.q.UpdateOrganization(ctx, platformsqlc.UpdateOrganizationParams{
			ID: orgID, Name: "", UpdatedAt: timeToEpochMS(at),
		}); err != nil {
			return mapNotFound(err)
		}
		return tx.SetOrganizationStatus(ctx, orgID, domain.OrgDeleted, at)
	})
}

func toDomainOrganization(row platformsqlc.Organization) domain.Organization {
	return domain.Organization{
		ID:        row.ID,
		Name:      row.Name,
		Status:    domain.OrgStatus(row.Status),
		UpdatedAt: epochMSToTime(row.UpdatedAt),
	}
}
