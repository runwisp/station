package taskmgmt

import (
	"context"
	"fmt"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/logobject"
)

// SetAudit wires the audit log the task, schedule and org setting changes are
// recorded in. Without one nothing is recorded.
func (s *Service) SetAudit(a core.AuditRecorder) { s.audit = a }

// SetArchives sets the blob store deletes reach. Without it a deleted
// task's or runner's log archives stay on disk (tests).
func (s *Service) SetArchives(a logobject.ArchiveDeleter) { s.archives = a }

// deleteArchives deletes paths' log archives, a no-op before SetArchives.
func (s *Service) deleteArchives(ctx context.Context, orgID string, paths []string) error {
	if s.archives == nil {
		return nil
	}
	if err := s.archives.Delete(ctx, orgID, paths); err != nil {
		return fmt.Errorf("delete log archives: %w", err)
	}
	return nil
}

func (s *Service) record(ctx context.Context, orgID string, e domain.AuditEntry) {
	if s.audit != nil {
		s.audit.Record(ctx, orgID, e)
	}
}

// recordTask audits a change to one task (its schedules and triggers
// included: they change through the task).
func (s *Service) recordTask(ctx context.Context, orgID, action string, t domain.Task, details map[string]any) {
	s.record(ctx, orgID, domain.AuditEntry{
		Action: action, TargetKind: "task", TargetID: t.ID, TargetName: t.Name, Details: details,
	})
}

// updateDetails says what a task update touched beyond its own fields.
func updateDetails(schedulesChanged bool) map[string]any {
	if !schedulesChanged {
		return nil
	}
	return map[string]any{"schedulesChanged": true}
}
