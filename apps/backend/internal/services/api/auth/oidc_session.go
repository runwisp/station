package authsvc

import (
	"context"
	"errors"

	"github.com/runwisp/station-backend/internal/auth/oidc"
	"github.com/runwisp/station-backend/internal/core"
)

// RevalidateSession reports whether sess may serve the request. Sessions
// started by single sign-on carry a revalidation time; once it has passed,
// the first request checks the session with the provider, lazily, so idle
// sessions cost nothing:
//
//   - with a refresh token, the provider is asked to redeem it. Success
//     keeps the session for another hour; a refusal (the user was disabled
//     or removed there) ends it and pauses the user's API tokens until they
//     sign in again; any other failure keeps it and retries in a
//     few minutes, so a provider outage doesn't sign everyone out.
//   - without one, the session ends: its time was the ID token's expiry.
//
// A database error keeps the session for this request; the next one retries.
//
// A password session (no revalidation time) is refused and revoked while
// password sign-in is off: one started before RUNWISP_OIDC_ONLY was set
// would otherwise keep going until it expired.
func (s *Service) RevalidateSession(ctx context.Context, sess core.Session) bool {
	if sess.RevalidateAt.IsZero() {
		if s.passwordLoginDisabled() && !sess.APIToken && !s.operatorWhilePaused(ctx, sess.UserID) {
			_ = s.sessions.Revoke(ctx, sess.ID)
			return false
		}
		return true
	}
	if s.clock.Now().Before(sess.RevalidateAt) {
		return true
	}
	// Concurrent requests of one session share one check: with rotating
	// refresh tokens a second redemption of the same token would be refused.
	v, _, _ := s.oidcChecks.Do(sess.ID, func() (any, error) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), oidcCheckTimeout)
		defer cancel()
		return s.revalidate(ctx, sess), nil
	})
	return v.(bool)
}

func (s *Service) revalidate(ctx context.Context, sess core.Session) bool {
	if s.oidc == nil {
		// Single sign-on was turned off: nothing can vouch for the session.
		_ = s.sessions.Revoke(ctx, sess.ID)
		return false
	}
	log := s.oidc.Logger.With("userId", sess.UserID)
	refresh, at, ok, err := s.oidc.Sessions.OIDC(ctx, sess.ID)
	switch {
	case err != nil:
		log.Warn("single sign-on session check: read session", "err", err)
		return true
	case !ok:
		return false
	case s.clock.Now().Before(at):
		return true // checked since this request looked it up
	case refresh == nil:
		_ = s.sessions.Revoke(ctx, sess.ID)
		return false
	}

	next, err := s.oidc.Provider.Refresh(ctx, *refresh)
	now := s.clock.Now().UTC()
	// A slow provider may have used up ctx; the outcome must still be
	// written, or every request would wait on the provider again.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), oidcWriteTimeout)
	defer cancel()
	switch {
	case errors.Is(err, oidc.ErrRevoked):
		// A request that read the row before a concurrent check rotated the
		// token presents the old one; that check's outcome stands.
		if _, at, ok, rerr := s.oidc.Sessions.OIDC(ctx, sess.ID); rerr == nil && ok && now.Before(at) {
			return true
		}
		log.Info("single sign-on session ended: the provider refused to renew it", "err", err)
		_ = s.sessions.Revoke(ctx, sess.ID)
		// The user may have been offboarded: their API tokens pause until
		// they sign in through the provider again.
		s.oidcVouched(ctx, sess.UserID, nil)
		return false
	case err != nil:
		log.Warn("single sign-on session check failed; retrying later", "err", err)
		if err := s.oidc.Sessions.SetOIDC(ctx, sess.ID, refresh, now.Add(oidcRetryAfter)); err != nil {
			log.Warn("single sign-on session check: write session", "err", err)
		}
		return true
	}
	if err := s.oidc.Sessions.SetOIDC(ctx, sess.ID, &next, now.Add(oidcRevalidateEvery)); err != nil {
		log.Warn("single sign-on session check: write session", "err", err)
	}
	s.oidcVouched(ctx, sess.UserID, &now)
	return true
}
