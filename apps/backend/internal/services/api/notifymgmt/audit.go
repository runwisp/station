package notifymgmt

import (
	"context"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
)

// SetAudit wires the audit log notifier and notification route changes are
// recorded in. Without one nothing is recorded.
func (s *Service) SetAudit(a core.AuditRecorder) { s.audit = a }

func (s *Service) record(ctx context.Context, orgID, action, kind, id, name string) {
	if s.audit != nil {
		s.audit.Record(ctx, orgID, domain.AuditEntry{Action: action, TargetKind: kind, TargetID: id, TargetName: name})
	}
}
