package platformrepo

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	platformsqlc "github.com/runwisp/station-backend/internal/db/platform/sqlc"
	"github.com/runwisp/station-backend/internal/domain"
)

// InsertRole writes a new role row and returns the created domain value.
func (r *Repo) InsertRole(ctx context.Context, role domain.Role) (domain.Role, error) {
	permsJSON, err := json.Marshal(role.Permissions)
	if err != nil {
		return domain.Role{}, fmt.Errorf("repo: insert role: marshal permissions: %w", err)
	}

	row, err := r.q.InsertRole(ctx, platformsqlc.InsertRoleParams{
		ID:          role.ID,
		OrgID:       role.OrgID,
		Name:        role.Name,
		Description: role.Description,
		Permissions: string(permsJSON),
		UpdatedAt:   timeToEpochMS(role.UpdatedAt),
	})
	if err != nil {
		return domain.Role{}, mapNotFound(err)
	}
	return toDomainRole(row)
}

// GetRolesByOrgID returns all roles for the given org.
func (r *Repo) GetRolesByOrgID(ctx context.Context, orgID string) ([]domain.Role, error) {
	rows, err := r.q.GetRolesByOrgID(ctx, orgID)
	if err != nil {
		return nil, err
	}
	return mapRows(rows, toDomainRole)
}

// ListRolePage reads one page of the org's roles in name order after the
// name after ("" for the first page); q is a substring of the name or
// description, any case.
func (r *Repo) ListRolePage(ctx context.Context, orgID, q, after string, limit int) ([]domain.Role, error) {
	rows, err := r.q.ListRolePage(ctx, platformsqlc.ListRolePageParams{OrgID: orgID, After: after, Q: strings.ToLower(q), Limit: int64(limit)})
	if err != nil {
		return nil, err
	}
	return mapRows(rows, toDomainRole)
}

// CountRoles counts the roles matching q, up to limit.
func (r *Repo) CountRoles(ctx context.Context, orgID, q string, limit int) (int, error) {
	n, err := r.q.CountRoles(ctx, platformsqlc.CountRolesParams{OrgID: orgID, Q: strings.ToLower(q), Limit: int64(limit)})
	return int(n), err
}

// GetRoleByID fetches a single role.
func (r *Repo) GetRoleByID(ctx context.Context, id string) (domain.Role, error) {
	row, err := r.q.GetRoleByID(ctx, id)
	if err != nil {
		return domain.Role{}, mapNotFound(err)
	}
	return toDomainRole(row)
}

// GetRoleByOrgName looks up a role by (orgID, name).
func (r *Repo) GetRoleByOrgName(ctx context.Context, orgID, name string) (domain.Role, error) {
	row, err := r.q.GetRoleByOrgName(ctx, platformsqlc.GetRoleByOrgNameParams{
		OrgID: orgID,
		Name:  name,
	})
	if err != nil {
		return domain.Role{}, mapNotFound(err)
	}
	return toDomainRole(row)
}

// UpdateRole rewrites the mutable fields of a role row.
func (r *Repo) UpdateRole(ctx context.Context, role domain.Role) (domain.Role, error) {
	permsJSON, err := json.Marshal(role.Permissions)
	if err != nil {
		return domain.Role{}, fmt.Errorf("repo: update role: marshal permissions: %w", err)
	}
	row, err := r.q.UpdateRole(ctx, platformsqlc.UpdateRoleParams{
		ID:          role.ID,
		Name:        role.Name,
		Description: role.Description,
		Permissions: string(permsJSON),
		UpdatedAt:   timeToEpochMS(role.UpdatedAt),
	})
	if err != nil {
		return domain.Role{}, mapNotFound(err)
	}
	return toDomainRole(row)
}

// DeleteRole removes a role row.
func (r *Repo) DeleteRole(ctx context.Context, id string) error {
	return r.q.DeleteRole(ctx, id)
}

// CountMembersWithRole reports how many members in the org currently hold the
// given role ID. Refuses role deletion when > 0.
func (r *Repo) CountMembersWithRole(ctx context.Context, orgID, roleID string) (int64, error) {
	return r.q.CountMembersWithRole(ctx, platformsqlc.CountMembersWithRoleParams{
		OrgID:     orgID,
		RoleToken: `"` + roleID + `"`,
	})
}

func toDomainRole(row platformsqlc.Role) (domain.Role, error) {
	var perms []string
	if err := json.Unmarshal([]byte(row.Permissions), &perms); err != nil {
		return domain.Role{}, fmt.Errorf("repo: parse role permissions: %w", err)
	}
	return domain.Role{
		ID:          row.ID,
		OrgID:       row.OrgID,
		Name:        row.Name,
		Description: row.Description,
		Permissions: perms,
		UpdatedAt:   epochMSToTime(row.UpdatedAt),
	}, nil
}
