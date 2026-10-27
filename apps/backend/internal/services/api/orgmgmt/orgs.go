package orgmgmt

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/rbac"
	"github.com/runwisp/station-backend/internal/util"
	"github.com/runwisp/station-backend/internal/util/slug"
)

// CreateOrg creates a new organization with the calling user as the sole
// owner-member, seeds the three default roles, and runs the org provisioner
// (core.OrgProvisioner). The session's active org is updated to the new ID and permissions
// are refreshed to ["*"].
//
// Provisioning is a resumable saga: the platform row + roles + member are
// committed with status='provisioning', the provisioner runs (idempotent),
// and only then is the row flipped to 'active'. A crash between
// the commit and the flip leaves a 'provisioning' org that login + listing
// surfaces hide; re-issuing the same CreateOrg call detects that half-done org
// (same name, owned by the caller) and re-drives provisioning to completion
// rather than orphaning it or duplicating it.
func (s *Service) CreateOrg(ctx context.Context, sess core.Session, name string) (domain.Organization, error) {
	now := s.clock.Now().UTC()

	// Resume a half-provisioned org for this caller before allocating a new
	// one, so a retried create finishes the original instead of duplicating.
	if resumed, ok, err := s.resumableOrg(ctx, sess, name); err != nil {
		return domain.Organization{}, err
	} else if ok {
		return s.finishProvisioning(ctx, sess, resumed)
	}

	orgID, err := s.allocateOrgID(ctx, name)
	if err != nil {
		return domain.Organization{}, err
	}

	var created domain.Organization
	if err := s.repo.RunInTx(ctx, func(tx Repo) error {
		// Counted inside the transaction: SERIALIZABLE makes parallel creates
		// see each other's still-provisioning org.
		if err := s.underOrgLimit(ctx, tx, sess.UserID); err != nil {
			return err
		}
		org, err := tx.InsertOrganization(ctx, domain.Organization{
			ID:        orgID,
			Name:      name,
			Status:    domain.OrgProvisioning,
			UpdatedAt: now,
		})
		if err != nil {
			return fmt.Errorf("insert org: %w", err)
		}
		created = org

		ownerRoleID := ""
		for _, def := range rbac.DefaultOrgRoles {
			rid := util.NewULID()
			role := domain.Role{
				ID:          rid,
				OrgID:       orgID,
				Name:        def.Name,
				Description: def.Description,
				Permissions: def.Permissions,
				UpdatedAt:   now,
			}
			if _, err := tx.InsertRole(ctx, role); err != nil {
				return fmt.Errorf("insert role %q: %w", def.Name, err)
			}
			if def.Name == "Owner" {
				ownerRoleID = rid
			}
		}

		uid := sess.UserID
		member := domain.Member{
			ID:        util.NewULID(),
			OrgID:     orgID,
			UserID:    &uid,
			Roles:     []string{ownerRoleID},
			Status:    domain.MemberActive,
			UpdatedAt: now,
		}
		if _, err := tx.InsertMember(ctx, member); err != nil {
			return fmt.Errorf("insert member: %w", err)
		}
		return nil
	}); err != nil {
		return domain.Organization{}, fmt.Errorf("orgmgmt: create org: %w", err)
	}

	return s.finishProvisioning(ctx, sess, created)
}

