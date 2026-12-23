package taskmgmt

import (
	"context"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
)

// OrgRetention returns the org's retention overrides; a nil field means the
// station default applies.
func (s *Service) OrgRetention(ctx context.Context, orgID string) (domain.OrgRetention, error) {
	return core.Query(ctx, s.repo, orgID, func(repo Repo) (domain.OrgRetention, error) {
		return repo.GetOrgRetention(ctx)
	})
}

// SetOrgRetention stores the org's retention overrides; a nil field resets
// that knob to the station default. Runs apply from the next run insert on,
// the audit retention from the next audit event on.
func (s *Service) SetOrgRetention(ctx context.Context, orgID string, v domain.OrgRetention) error {
	if (v.Runs != nil && *v.Runs < 0) || (v.AuditDays != nil && (*v.AuditDays < 0 || *v.AuditDays > domain.MaxAuditDays)) {
		return ErrInvalidRetention
	}
	if err := s.withRepo(ctx, orgID, func(repo Repo) error {
		return repo.SetOrgRetention(ctx, v)
	}); err != nil {
		return err
	}
	s.record(ctx, orgID, domain.AuditEntry{
		Action: "settings.update", TargetKind: "org", TargetID: orgID,
		Details: map[string]any{"retentionRuns": retentionDetail(v.Runs), "auditRetentionDays": retentionDetail(v.AuditDays)},
	})
	return nil
}

func retentionDetail(v *int) any {
	if v == nil {
		return "default"
	}
	return *v
}
