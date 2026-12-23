package taskmgmt

import (
	"cmp"
	"context"
	"fmt"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
)

// ErrInvalidLogStorage rejects an unknown log storage mode.
var ErrInvalidLogStorage = fmt.Errorf("%w log storage mode", ErrInvalid)

// OrgLogStorage returns the org's log storage mode; "" means the deployment
// default applies. Tasks that don't pick a mode inherit it.
func (s *Service) OrgLogStorage(ctx context.Context, orgID string) (domain.LogStorage, error) {
	return core.Query(ctx, s.repo, orgID, func(repo Repo) (domain.LogStorage, error) {
		return repo.GetOrgLogStorage(ctx)
	})
}

// SetDefaultLogStorage sets the deployment default log storage mode, for
// tasks and orgs that pick none.
func (s *Service) SetDefaultLogStorage(mode domain.LogStorage) { s.defaultLogStorage = mode }

// logStorage resolves t's log storage mode the way uploads do: the task's,
// else its org's, else the deployment default. A failed org read falls
// through to the default.
func (s *Service) logStorage(ctx context.Context, orgID string, t domain.Task) domain.LogStorage {
	if t.LogStorage != "" {
		return t.LogStorage
	}
	org, _ := s.OrgLogStorage(ctx, orgID)
	return cmp.Or(org, s.defaultLogStorage, domain.LogStorageArchive)
}

// SetOrgLogStorage stores the org's log storage mode; "" resets it to the
// deployment default. It applies from the next dispatch on.
func (s *Service) SetOrgLogStorage(ctx context.Context, orgID string, mode domain.LogStorage) error {
	if mode != "" && !mode.Valid() {
		return ErrInvalidLogStorage
	}
	if err := s.withRepo(ctx, orgID, func(repo Repo) error {
		return repo.SetOrgLogStorage(ctx, mode)
	}); err != nil {
		return err
	}
	s.record(ctx, orgID, domain.AuditEntry{
		Action: "settings.update", TargetKind: "org", TargetID: orgID,
		Details: map[string]any{"logStorage": cmp.Or(string(mode), "default")},
	})
	return nil
}
