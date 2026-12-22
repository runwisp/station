package orgmgmt

import (
	"cmp"
	"context"
	"errors"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/ptr"
)

// SetAudit wires the audit log organization, member, role and API token
// changes are recorded in. Without one nothing is recorded.
func (s *Service) SetAudit(a core.AuditRecorder) { s.audit = a }

func (s *Service) record(ctx context.Context, orgID string, e domain.AuditEntry) {
	if s.audit != nil {
		s.audit.Record(ctx, orgID, e)
	}
}

// recordMember audits a change to a membership, naming it by its user, or by
// the invited address while it is an invite.
func (s *Service) recordMember(ctx context.Context, action string, m domain.Member, details map[string]any) {
	if s.audit == nil {
		return
	}
	var name string
	switch {
	case m.InvitedEmail != nil:
		name = *m.InvitedEmail
	case m.UserID != nil:
		if u, err := s.repo.GetUserByID(ctx, *m.UserID); err == nil {
			name = cmp.Or(u.Name, u.Email)
		}
	}
	s.record(ctx, m.OrgID, domain.AuditEntry{
		Action: action, TargetKind: "member", TargetID: m.ID, TargetName: name, Details: details,
	})
}

// grantDetails is the audit detail of a membership's grants: its role names
// (an unknown role id stays as is) and direct permissions.
func grantDetails(roles []domain.Role, roleIDs, perms []string) map[string]any {
	names := make([]string, 0, len(roleIDs))
	for _, id := range roleIDs {
		name := id
		for _, r := range roles {
			if r.ID == id {
				name = r.Name
				break
			}
		}
		names = append(names, name)
	}
	return map[string]any{"roles": names, "permissions": ptr.OrEmpty(perms)}
}

// UserNames resolves user ids to display names (the name, else the email).
// A user that no longer exists is left out, so the caller can tell a deleted
// user apart.
func (s *Service) UserNames(ctx context.Context, ids []string) (map[string]string, error) {
	out := make(map[string]string, len(ids))
	for _, id := range ids {
		if _, done := out[id]; done || id == "" {
			continue
		}
		u, err := s.repo.GetUserByID(ctx, id)
		if err != nil {
			if errors.Is(err, core.ErrNotFound) {
				continue
			}
			return nil, err
		}
		out[id] = cmp.Or(u.Name, u.Email)
	}
	return out, nil
}

// recordRole audits a change to a role, with the permissions it now grants.
func (s *Service) recordRole(ctx context.Context, orgID, action string, r domain.Role) {
	s.record(ctx, orgID, domain.AuditEntry{
		Action: action, TargetKind: "role", TargetID: r.ID, TargetName: r.Name,
		Details: map[string]any{"permissions": r.Permissions},
	})
}
