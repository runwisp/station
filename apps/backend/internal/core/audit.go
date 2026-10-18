package core

import (
	"context"

	"github.com/runwisp/station-backend/internal/domain"
)

// AuditRecorder writes the audit log. A management service calls Record after
// its change has committed; the recorder takes the actor from ctx (the
// request's session). Record is best-effort: it logs a failure and never
// fails the caller's request.
type AuditRecorder interface {
	Record(ctx context.Context, orgID string, e domain.AuditEntry)
}

// UserNamer resolves user ids to display names (the name, else the email). A
// user that no longer exists is absent from the result.
type UserNamer interface {
	UserNames(ctx context.Context, ids []string) (map[string]string, error)
}
