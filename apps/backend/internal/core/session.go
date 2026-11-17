package core

import (
	"context"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
)

// Session is the in-memory shape of a stored session blob. The user record
// is fetched lazily by the auth middleware; the slice of permissions is
// already-resolved (membership + roles flattened at session create/refresh
// time).
type Session struct {
	ID     string
	UserID string // for an API-token session: the token's creator
	// APIToken marks a session synthesized from an org API token (never
	// stored). The Permissions middleware confines such sessions to
	// {orgId}-scoped operations.
	APIToken    bool
	ActiveOrgID string
	Permissions []string
	IP          string
	UserAgent   string
	CreatedAt   time.Time
	LastSeenAt  time.Time
	ExpiresAt   time.Time
	// RevalidateAt is when a session started by single sign-on is next
	// checked with the provider; zero for every other session.
	RevalidateAt time.Time
}

// SessionStore is the session registry. Sliding TTL of 30 days
// + per-user cap of 10 sessions are enforced in the implementation, not the
// caller.
type SessionStore interface {
	// Create issues a new session for the given user. activeOrgID may be ""
	// when the user has no org membership. The implementation caps at 10 per
	// user and drops evicted sessions atomically with the insert.
	Create(ctx context.Context, user domain.User, activeOrgID, ip, ua string, perms []string) (sessionID string, err error)

	// Lookup fetches the session and refreshes its sliding TTL. ok=false
	// when the session is missing or expired.
	Lookup(ctx context.Context, sessionID string) (sess Session, ok bool, err error)

	// Revoke deletes a single session.
	Revoke(ctx context.Context, sessionID string) error

	// RevokeAllForUser deletes every session for a user (used on
	// password change / explicit log-out-everywhere).
	RevokeAllForUser(ctx context.Context, userID string) error

	// RefreshPermissions updates the cached permission slice on every
	// session for a user. Called when membership or roles change.
	RefreshPermissions(ctx context.Context, userID string, perms []string) error

	// RefreshPermissionsForOrg is the per-org variant of RefreshPermissions:
	// it rewrites permissions only on sessions whose ActiveOrgID matches
	// orgID. Used when a member's role or permissions change in one org but
	// they hold sessions in another.
	RefreshPermissionsForOrg(ctx context.Context, userID, orgID string, perms []string) error

	// UpdateActiveOrg atomically sets the active org and refreshes the
	// permission blob on a single session. Called by POST /me/active-org.
	UpdateActiveOrg(ctx context.Context, sessionID, orgID string, perms []string) error
}
