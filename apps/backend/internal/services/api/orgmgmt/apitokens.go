package orgmgmt

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/runwisp/station-backend/internal/auth/apikey"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/pagecursor"
	"github.com/runwisp/station-backend/internal/util"
)

// lastUsedGranularity bounds last_used_at writes to one per token per minute,
// so a CI job hammering the API costs one platform-DB read per call, not a write.
const lastUsedGranularity = time.Minute

// ListAPITokens reads one page of orgID's API tokens, newest first (never
// the plaintext): after is the last id of the previous page ("" for the
// first). total is set on the first page only.
func (s *Service) ListAPITokens(ctx context.Context, orgID, after string, limit int) (tokens []domain.APIToken, more bool, total *int, err error) {
	tokens, more, total, err = pagecursor.Read(limit, after == "",
		func(limit int) ([]domain.APIToken, error) { return s.repo.ListAPITokenPage(ctx, orgID, after, limit) },
		func(limit int) (int, error) { return s.repo.CountAPITokens(ctx, orgID, limit) })
	if err != nil {
		return nil, false, nil, fmt.Errorf("orgmgmt: list api tokens: %w", err)
	}
	return tokens, more, total, nil
}

// CreateAPIToken mints a token for orgID whose permissions are fixed to perms.
// Every entry must be valid and already held by the creating session, so a
// token can never out-rank the user who made it. expiresInDays <= 0 = never
// expires. Returns the stored row and the plaintext (the only time it exists).
func (s *Service) CreateAPIToken(ctx context.Context, sess core.Session, orgID, name string, perms []string, expiresInDays int) (domain.APIToken, string, error) {
	if sess.APIToken {
		return domain.APIToken{}, "", ErrAPITokenCreator
	}
	if len(perms) == 0 {
		return domain.APIToken{}, "", fmt.Errorf("%w: at least one permission is required", ErrInvalidPermission)
	}
	if err := validatePermissions(perms); err != nil {
		return domain.APIToken{}, "", err
	}
	if err := requireHeld(sess, perms); err != nil {
		return domain.APIToken{}, "", err
	}

	now := s.clock.Now().UTC()
	// Expired tokens no longer authenticate; dropping them here keeps the
	// org's rows bounded by the cap on live ones.
	if err := s.repo.DeleteExpiredAPITokens(ctx, orgID, now); err != nil {
		return domain.APIToken{}, "", fmt.Errorf("orgmgmt: create api token: purge expired: %w", err)
	}
	if live, err := s.repo.CountLiveAPITokens(ctx, orgID, now, maxOrgAPITokens); err != nil {
		return domain.APIToken{}, "", fmt.Errorf("orgmgmt: create api token: %w", err)
	} else if live >= maxOrgAPITokens {
		return domain.APIToken{}, "", ErrAPITokenLimit
	}

	plain, hash, hint, err := apikey.Mint()
	if err != nil {
		return domain.APIToken{}, "", err
	}
	t := domain.APIToken{
		ID:          util.NewULID(),
		OrgID:       orgID,
		Name:        name,
		Hash:        hash,
		Hint:        hint,
		CreatedBy:   sess.UserID,
		Permissions: perms,
		CreatedAt:   now,
	}
	if expiresInDays > 0 {
		exp := now.AddDate(0, 0, expiresInDays)
		t.ExpiresAt = &exp
	}
	created, err := s.repo.InsertAPIToken(ctx, t)
	if err != nil {
		return domain.APIToken{}, "", fmt.Errorf("orgmgmt: create api token: %w", err)
	}
	s.record(ctx, orgID, domain.AuditEntry{
		Action: "api_token.create", TargetKind: "api_token", TargetID: created.ID, TargetName: created.Name,
		Details: map[string]any{"permissions": created.Permissions},
	})
	return created, plain, nil
}

// RevokeAPIToken deletes a token of orgID. Someone else's token may only be
// revoked by a session holding all its permissions, so a member can't cut off
// the automation of those who out-rank them.
func (s *Service) RevokeAPIToken(ctx context.Context, sess core.Session, orgID, tokenID string) error {
	t, err := s.repo.GetAPIToken(ctx, orgID, tokenID)
	if errors.Is(err, core.ErrNotFound) {
		return ErrAPITokenNotFound
	} else if err != nil {
		return fmt.Errorf("orgmgmt: revoke api token: %w", err)
	}
	if t.CreatedBy != sess.UserID {
		if err := requireHeld(sess, t.Permissions); err != nil {
			return err
		}
	}
	if err := s.repo.DeleteAPIToken(ctx, orgID, tokenID); err != nil {
		if errors.Is(err, core.ErrNotFound) {
			return ErrAPITokenNotFound
		}
		return fmt.Errorf("orgmgmt: revoke api token: %w", err)
	}
	s.record(ctx, orgID, domain.AuditEntry{Action: "api_token.revoke", TargetKind: "api_token", TargetID: tokenID})
	return nil
}

// AuthenticateAPIToken implements core.APITokenAuthenticator: it resolves a
// plaintext token to a synthetic session scoped to the token's org with the
// token's fixed permissions.
func (s *Service) AuthenticateAPIToken(ctx context.Context, token string) (core.Session, bool, error) {
	t, err := s.repo.GetAPITokenByHash(ctx, apikey.Hash(token))
	if err != nil {
		if errors.Is(err, core.ErrNotFound) {
			return core.Session{}, false, nil
		}
		return core.Session{}, false, fmt.Errorf("orgmgmt: authenticate api token: %w", err)
	}
	now := s.clock.Now().UTC()
	if t.ExpiresAt != nil && !now.Before(*t.ExpiresAt) {
		return core.Session{}, false, nil
	}
	if s.ssoTokenWindow > 0 {
		linked, checkedAt, err := s.repo.UserOIDCStanding(ctx, t.CreatedBy)
		if err != nil {
			return core.Session{}, false, fmt.Errorf("orgmgmt: authenticate api token: owner standing: %w", err)
		}
		// Offboarding happens at the provider, which Station only hears from
		// when the user signs in or a session renews: a linked user's tokens
		// last as long as that word is recent.
		if linked && (checkedAt == nil || now.Sub(*checkedAt) > s.ssoTokenWindow) {
			return core.Session{}, false, core.ErrAPITokenPaused
		}
	}
	if t.LastUsedAt == nil || now.Sub(*t.LastUsedAt) >= lastUsedGranularity {
		if err := s.repo.TouchAPITokenLastUsed(ctx, t.ID, now); err != nil {
			s.logger.Warn("api token last-used update failed", "err", err)
		}
	}
	sess := core.Session{
		ID:          "apikey:" + t.ID,
		UserID:      t.CreatedBy,
		ActiveOrgID: t.OrgID,
		Permissions: t.Permissions,
		APIToken:    true,
		CreatedAt:   t.CreatedAt,
	}
	if t.ExpiresAt != nil {
		sess.ExpiresAt = *t.ExpiresAt
	}
	return sess, true, nil
}
