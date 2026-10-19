package session

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/runwisp/station-backend/internal/platform/ptr"

	"github.com/runwisp/station-backend/internal/core"
	platformsqlc "github.com/runwisp/station-backend/internal/db/platform/sqlc"
	"github.com/runwisp/station-backend/internal/domain"
)

// DBStore is the core.SessionStore: it persists sessions in the platform
// DB. Sessions are the one piece of state that must survive a restart (a lossy
// store would log every user out on every restart) so they live in Postgres while
// the rest of the ephemeral state is in-memory (see internal/platform/memstate).
//
// It uses the `sessions` table (001_initial.sql): the row
// `id` and `token` columns both hold the v2 token's SHA-256 digest (the raw
// token is never persisted), and `updated_at` doubles as the last sliding-TTL
// touch (throttled to TouchEvery). The 30-day sliding TTL and
// 10-session-per-user cap are enforced here in Go.
type DBStore struct {
	q   *platformsqlc.Queries
	now func() time.Time
}

var _ core.SessionStore = (*DBStore)(nil)

// NewDBStore constructs a DBStore over the platform DB's query set. now is the
// clock (nil = time.Now); tests pass a fake one.
func NewDBStore(q *platformsqlc.Queries, now func() time.Time) *DBStore {
	if now == nil {
		now = time.Now
	}
	return &DBStore{q: q, now: now}
}

// Create issues a new session, enforces the 10-session cap, and returns the v2
// cookie token. Only the secret's SHA-256 digest is persisted.
func (s *DBStore) Create(ctx context.Context, user domain.User, activeOrgID, ip, ua string, perms []string) (string, error) {
	token, digest, err := MintToken(user.ID)
	if err != nil {
		return "", err
	}
	now := s.now().UTC()
	permsJSON, err := json.Marshal(perms)
	if err != nil {
		return "", fmt.Errorf("session: create: marshal perms: %w", err)
	}
	// The nullable TEXT columns store an empty string as non-NULL "" (so the
	// active_org_id equality in RefreshPermissionsForOrg matches); a NULL
	// read maps back to "".
	if err := s.q.InsertSession(ctx, platformsqlc.InsertSessionParams{
		ID:          digest,
		Token:       digest,
		UserID:      user.ID,
		ActiveOrgID: new(activeOrgID),
		Permissions: new(string(permsJSON)),
		IpAddress:   new(ip),
		UserAgent:   new(ua),
		CreatedAt:   now.UnixMilli(),
		UpdatedAt:   now.UnixMilli(),
		ExpiresAt:   now.Add(TTL).UnixMilli(),
	}); err != nil {
		return "", fmt.Errorf("session: create: insert: %w", err)
	}
	// Enforce the per-user cap: keep the newest Cap rows, drop the rest.
	if err := s.q.EvictSessionsOverCap(ctx, platformsqlc.EvictSessionsOverCapParams{
		UserID: user.ID,
		Limit:  Cap,
	}); err != nil {
		return "", fmt.Errorf("session: create: evict: %w", err)
	}
	// Best-effort sweep of everyone's expired rows; the next sign-in retries.
	_ = s.q.DeleteExpiredSessions(ctx, now.UnixMilli())
	return token, nil
}

// Lookup fetches a session and refreshes its sliding TTL. ok=false for missing,
// expired, or malformed tokens.
func (s *DBStore) Lookup(ctx context.Context, token string) (core.Session, bool, error) {
	userID, suffix, ok := ParseToken(token)
	if !ok {
		return core.Session{}, false, nil
	}
	rows, err := s.q.GetSession(ctx, platformsqlc.GetSessionParams{ID: suffix, UserID: userID})
	if err != nil {
		return core.Session{}, false, fmt.Errorf("session: lookup: %w", err)
	}
	if len(rows) == 0 {
		return core.Session{}, false, nil
	}
	row := rows[0]

	now := s.now().UTC()
	expiresAt := time.UnixMilli(row.ExpiresAt).UTC()
	endsAt := time.UnixMilli(row.CreatedAt).UTC().Add(MaxAge)
	if now.After(expiresAt) || now.After(endsAt) {
		return core.Session{}, false, nil
	}

	// A deleted active org is no active org (middleware.ForOrg then refuses
	// its requests), and the cached permissions, which are its, go with it.
	activeOrgID := ptr.Deref(row.ActiveOrgID)
	if row.ActiveOrgDeleted {
		activeOrgID = ""
	}
	var perms []string
	if p := ptr.Deref(row.Permissions); p != "" && activeOrgID != "" {
		if err := json.Unmarshal([]byte(p), &perms); err != nil {
			return core.Session{}, false, fmt.Errorf("session: lookup: parse permissions: %w", err)
		}
	}

	// Sliding-TTL refresh, at most once per TouchEvery (updated_at is the last
	// touch). Best-effort: a failure leaves the still-valid session.
	if now.Sub(time.UnixMilli(row.UpdatedAt)) >= TouchEvery {
		expiresAt = now.Add(TTL)
		if expiresAt.After(endsAt) {
			expiresAt = endsAt
		}
		_ = s.q.TouchSession(ctx, platformsqlc.TouchSessionParams{
			UpdatedAt: now.UnixMilli(),
			ExpiresAt: expiresAt.UnixMilli(),
			ID:        suffix,
			UserID:    userID,
		})
	}

	sess := core.Session{
		ID:          token,
		UserID:      row.UserID,
		ActiveOrgID: activeOrgID,
		Permissions: perms,
		IP:          ptr.Deref(row.IpAddress),
		UserAgent:   ptr.Deref(row.UserAgent),
		CreatedAt:   time.UnixMilli(row.CreatedAt).UTC(),
		LastSeenAt:  now,
		ExpiresAt:   expiresAt,
	}
	if row.OidcRevalidateAt != nil {
		sess.RevalidateAt = time.UnixMilli(*row.OidcRevalidateAt).UTC()
	}
	return sess, true, nil
}

// SetOIDC records a single sign-on session's sealed refresh token (nil when
// the provider gave none) and when it is next checked with the provider.
func (s *DBStore) SetOIDC(ctx context.Context, token string, refreshToken *string, revalidateAt time.Time) error {
	userID, suffix, ok := ParseToken(token)
	if !ok {
		return fmt.Errorf("session: set oidc: malformed token")
	}
	at := revalidateAt.UnixMilli()
	if err := s.q.SetSessionOIDC(ctx, platformsqlc.SetSessionOIDCParams{
		OidcRefreshToken: refreshToken,
		OidcRevalidateAt: &at,
		ID:               suffix,
		UserID:           userID,
	}); err != nil {
		return fmt.Errorf("session: set oidc: %w", err)
	}
	return nil
}

// OIDC reads what SetOIDC stored. ok=false when the session is gone or was
// not started by single sign-on.
func (s *DBStore) OIDC(ctx context.Context, token string) (refreshToken *string, revalidateAt time.Time, ok bool, err error) {
	userID, suffix, valid := ParseToken(token)
	if !valid {
		return nil, time.Time{}, false, nil
	}
	rows, err := s.q.GetSessionOIDC(ctx, platformsqlc.GetSessionOIDCParams{ID: suffix, UserID: userID})
	if err != nil {
		return nil, time.Time{}, false, fmt.Errorf("session: oidc: %w", err)
	}
	if len(rows) == 0 || rows[0].OidcRevalidateAt == nil {
		return nil, time.Time{}, false, nil
	}
	return rows[0].OidcRefreshToken, time.UnixMilli(*rows[0].OidcRevalidateAt).UTC(), true, nil
}

// Touch slides the session's expiry forward from now, unconditionally, unlike
// Lookup's own refresh, which is throttled to TouchEvery.
func (s *DBStore) Touch(ctx context.Context, token string) error {
	userID, suffix, ok := ParseToken(token)
	if !ok {
		return fmt.Errorf("session: touch: malformed token")
	}
	now := s.now().UTC()
	return s.q.TouchSession(ctx, platformsqlc.TouchSessionParams{
		UpdatedAt: now.UnixMilli(),
		ExpiresAt: now.Add(TTL).UnixMilli(),
		ID:        suffix,
		UserID:    userID,
	})
}

// Revoke deletes a single session.
func (s *DBStore) Revoke(ctx context.Context, token string) error {
	userID, suffix, ok := ParseToken(token)
	if !ok {
		return fmt.Errorf("session: revoke: malformed token")
	}
	if err := s.q.DeleteSession(ctx, platformsqlc.DeleteSessionParams{ID: suffix, UserID: userID}); err != nil {
		return fmt.Errorf("session: revoke: %w", err)
	}
	return nil
}

// RevokeAllForUser deletes every session for a user.
func (s *DBStore) RevokeAllForUser(ctx context.Context, userID string) error {
	if err := s.q.DeleteSessionsForUser(ctx, userID); err != nil {
		return fmt.Errorf("session: revoke all: %w", err)
	}
	return nil
}

// RefreshPermissions rewrites the cached permission slice on every session for
// a user.
func (s *DBStore) RefreshPermissions(ctx context.Context, userID string, perms []string) error {
	permsJSON, err := json.Marshal(perms)
	if err != nil {
		return fmt.Errorf("session: refresh perms: marshal: %w", err)
	}
	if err := s.q.RefreshSessionPermissions(ctx, platformsqlc.RefreshSessionPermissionsParams{
		Permissions: new(string(permsJSON)),
		UserID:      userID,
	}); err != nil {
		return fmt.Errorf("session: refresh perms: %w", err)
	}
	return nil
}

// RefreshPermissionsForOrg rewrites permissions only on sessions whose active
// org matches orgID.
func (s *DBStore) RefreshPermissionsForOrg(ctx context.Context, userID, orgID string, perms []string) error {
	permsJSON, err := json.Marshal(perms)
	if err != nil {
		return fmt.Errorf("session: refresh perms for org: marshal: %w", err)
	}
	if err := s.q.RefreshSessionPermissionsForOrg(ctx, platformsqlc.RefreshSessionPermissionsForOrgParams{
		Permissions: new(string(permsJSON)),
		UserID:      userID,
		ActiveOrgID: new(orgID),
	}); err != nil {
		return fmt.Errorf("session: refresh perms for org: %w", err)
	}
	return nil
}

// UpdateActiveOrg sets the active org and refreshes permissions on one session.
func (s *DBStore) UpdateActiveOrg(ctx context.Context, sessionID, orgID string, perms []string) error {
	userID, suffix, ok := ParseToken(sessionID)
	if !ok {
		return fmt.Errorf("session: update active org: malformed token")
	}
	permsJSON, err := json.Marshal(perms)
	if err != nil {
		return fmt.Errorf("session: update active org: marshal perms: %w", err)
	}
	if err := s.q.UpdateSessionActiveOrg(ctx, platformsqlc.UpdateSessionActiveOrgParams{
		ActiveOrgID: new(orgID),
		Permissions: new(string(permsJSON)),
		ID:          suffix,
		UserID:      userID,
	}); err != nil {
		return fmt.Errorf("session: update active org: %w", err)
	}
	return nil
}
