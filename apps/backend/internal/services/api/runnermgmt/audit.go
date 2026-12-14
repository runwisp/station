package runnermgmt

import (
	"context"
	"fmt"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/logobject"
	"github.com/runwisp/station-backend/internal/platform/secretbox"
)

// SetAudit wires the audit log runner and runner token changes are recorded
// in. Without one nothing is recorded.
func (s *Service) SetAudit(a core.AuditRecorder) { s.audit = a }

// SetFleet wires the live registry's fleet reads.
func (s *Service) SetFleet(f core.FleetReader) { s.fleet = f }

// SetArchives sets the blob store deletes reach. Without it a deleted
// task's or runner's log archives stay on disk (tests).
func (s *Service) SetArchives(a logobject.ArchiveDeleter) { s.archives = a }

// SetTokenKeys sets the box that seals minted token keys
// (config.RunnerKeyBox). Without it MintToken fails: a token whose key isn't
// stored could never authenticate.
func (s *Service) SetTokenKeys(b *secretbox.Box) { s.tokenKeys = b }

// SetSecrets sets the box runner secrets are sealed with (config.SecretsBox).
// Without it a request that sets a secret's value is refused.
func (s *Service) SetSecrets(b *secretbox.Box) { s.secrets = b }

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

// RecordRestart audits a restart request sent to a runner; delivered is
// whether any of its daemons accepted it.
func (s *Service) RecordRestart(ctx context.Context, orgID, runnerID string, delivered bool) {
	s.recordRunner(ctx, orgID, "runner.restart", runnerID, map[string]any{"delivered": delivered})
}

// RecordUpgrade audits an upgrade request sent to a runner; delivered is
// whether any of its daemons accepted it.
func (s *Service) RecordUpgrade(ctx context.Context, orgID, runnerID, version string, delivered bool) {
	s.recordRunner(ctx, orgID, "runner.upgrade", runnerID, map[string]any{"version": version, "delivered": delivered})
}

// recordRunner audits a change to a runner (its id doubles as its name).
func (s *Service) recordRunner(ctx context.Context, orgID, action, runnerID string, details map[string]any) {
	if s.audit != nil {
		s.audit.Record(ctx, orgID, domain.AuditEntry{
			Action: action, TargetKind: "runner", TargetID: runnerID, TargetName: runnerID, Details: details,
		})
	}
}
