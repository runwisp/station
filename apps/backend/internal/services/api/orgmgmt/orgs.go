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

// finishProvisioning runs the idempotent provisioner, flips the org to active, and points the caller's session at it.
// It is the shared tail of both a fresh CreateOrg and a resumed one. On a
// provisioning failure the org is left in 'provisioning' (invisible) so a
// later retry can resume it: nothing is orphaned or half-visible.
func (s *Service) finishProvisioning(ctx context.Context, sess core.Session, org domain.Organization) (domain.Organization, error) {
	if err := s.provisioner.ProvisionOrg(ctx, org.ID); err != nil {
		return domain.Organization{}, fmt.Errorf("%w: %w", ErrProvisioningFailed, err)
	}

	if err := s.repo.SetOrganizationStatus(ctx, org.ID, domain.OrgActive, s.clock.Now().UTC()); err != nil {
		return domain.Organization{}, fmt.Errorf("orgmgmt: activate org: %w", err)
	}
	org.Status = domain.OrgActive

	if err := s.sessions.UpdateActiveOrg(ctx, sess.ID, org.ID, []string{"*"}); err != nil {
		// Provisioning succeeded but the session refresh didn't: the org
		// is real and useful next request, so don't roll back. Log it.
		if s.logger != nil {
			s.logger.Warn("orgmgmt: create org: refresh session failed", "err", err, "orgId", org.ID)
		}
	}
	return org, nil
}

// underOrgLimit fails with ErrOrgLimit when userID already owns
// orgsPerUser orgs. Every org gets its own share of the station's per-org
// limits, so unlimited orgs would let one account multiply them.
func (s *Service) underOrgLimit(ctx context.Context, tx Repo, userID string) error {
	if s.orgsPerUser <= 0 {
		return nil
	}
	owned, err := tx.CountOwnedOrgs(ctx, userID, s.orgsPerUser)
	if err != nil {
		return fmt.Errorf("orgmgmt: count owned orgs: %w", err)
	}
	if owned >= s.orgsPerUser {
		return ErrOrgLimit
	}
	return nil
}

// resumableOrg looks for a half-provisioned org the caller can resume: same
// requested name, status 'provisioning', and the caller's active membership
// (only its creator has one while it provisions, so one user cannot hijack
// another's in-flight org). ok=false means "no resumable org: allocate a
// fresh one".
func (s *Service) resumableOrg(ctx context.Context, sess core.Session, name string) (domain.Organization, bool, error) {
	org, err := s.repo.FindProvisioningOrganization(ctx, name, sess.UserID)
	if errors.Is(err, core.ErrNotFound) {
		return domain.Organization{}, false, nil
	} else if err != nil {
		return domain.Organization{}, false, fmt.Errorf("orgmgmt: resume lookup: %w", err)
	}
	return org, true, nil
}

// GetOrg returns a single org by ID. The permission middleware has already
// verified the caller is a member of orgID before reaching this point.
func (s *Service) GetOrg(ctx context.Context, orgID string) (domain.Organization, error) {
	org, err := s.repo.GetOrganizationByID(ctx, orgID)
	if err != nil {
		if errors.Is(err, core.ErrNotFound) {
			return domain.Organization{}, ErrOrgNotFound
		}
		return domain.Organization{}, fmt.Errorf("orgmgmt: get org: %w", err)
	}
	return org, nil
}

// UpdateOrg renames an org.
func (s *Service) UpdateOrg(ctx context.Context, orgID, name string) (domain.Organization, error) {
	now := s.clock.Now().UTC()
	updated, err := s.repo.UpdateOrganization(ctx, domain.Organization{
		ID:        orgID,
		Name:      name,
		UpdatedAt: now,
	})
	if err != nil {
		if errors.Is(err, core.ErrNotFound) {
			return domain.Organization{}, ErrOrgNotFound
		}
		return domain.Organization{}, fmt.Errorf("orgmgmt: update org: %w", err)
	}
	s.record(ctx, orgID, domain.AuditEntry{Action: "org.update", TargetKind: "org", TargetID: orgID, TargetName: updated.Name})
	return updated, nil
}

// allocateOrgID slugifies name into the org ID, appending a 4-character hex
// suffix while that ID is taken. Distinct names can share a slug ("Foo" and
// "foo!"), and names needn't be unique at all (two teams may both call
// themselves "Ops"): the ID is what identifies an org, the name is kept
// verbatim.
func (s *Service) allocateOrgID(ctx context.Context, name string) (string, error) {
	base := slug.Make(name)
	candidate := base
	for attempt := 0; attempt < 5; attempt++ {
		_, err := s.repo.GetOrganizationByID(ctx, candidate)
		if errors.Is(err, core.ErrNotFound) {
			return candidate, nil
		}
		if err != nil {
			return "", fmt.Errorf("get org by id: %w", err)
		}
		suffix, err := randomSuffix()
		if err != nil {
			return "", err
		}
		candidate = base + "-" + suffix
	}
	return "", fmt.Errorf("orgmgmt: could not allocate unique org id after 5 attempts")
}

func randomSuffix() (string, error) {
	var b [2]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}
