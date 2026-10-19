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

