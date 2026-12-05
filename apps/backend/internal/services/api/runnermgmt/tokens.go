package runnermgmt

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/runwisp/station-backend/internal/auth/runnertoken"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/pagecursor"
)

const (
	defaultExpiresInDays = 365
	maxExpiresInDays     = 730
)

// MintTokenResult is the output of MintToken. Plaintext is included once;
// callers must surface it to the user immediately and never persist it.
type MintTokenResult struct {
	Token     string
	Hash      string
	Hint      string
	ExpiresAt time.Time
}

// MintToken generates a fresh runner token, persists its hash, and returns
// the plaintext form once. expiresInDays defaults to 365, capped at 730.
// createdBy is the minting user, kept so admins can find a leaver's tokens.
//
// revokeOthers revokes the runner's other tokens once the new one is stored,
// so a failure never leaves the runner without a token.
func (s *Service) MintToken(ctx context.Context, orgID, runnerID, createdBy string, expiresInDays int, revokeOthers bool) (MintTokenResult, error) {
	if expiresInDays <= 0 {
		expiresInDays = defaultExpiresInDays
	}
	if expiresInDays > maxExpiresInDays {
		expiresInDays = maxExpiresInDays
	}
	now := s.clock.Now().UTC()
	expiresAt := now.Add(time.Duration(expiresInDays) * 24 * time.Hour)

	tok, hash, key, hint, err := runnertoken.Mint(orgID, runnerID)
	if err != nil {
		return MintTokenResult{}, fmt.Errorf("runnermgmt: mint token: %w", err)
	}
	sealedKey, err := s.tokenKeys.Seal(string(key))
	if err != nil {
		return MintTokenResult{}, fmt.Errorf("runnermgmt: seal token key: %w", err)
	}

	var revoked []string
	if err := s.withRepo(ctx, orgID, func(repo Repo) error {
		if err := requireRunnerExists(ctx, repo, runnerID); err != nil {
			return err
		}
		// Expired tokens no longer authenticate. Dropping them here holds a
		// runner to maxRunnerTokens rows, so its token list fits one page.
		if err := repo.DeleteExpiredRunnerTokens(ctx, runnerID, now); err != nil {
			return err
		}
		live, err := repo.CountRunnerTokens(ctx, runnerID, now, maxRunnerTokens)
		if err != nil {
			return err
		}
		if live >= maxRunnerTokens && !revokeOthers {
			return ErrTokenLimit
		}
		if _, err := repo.InsertRunnerToken(ctx, domain.RunnerToken{
			Hash:      hash,
			RunnerID:  runnerID,
			Hint:      hint,
			CreatedAt: now,
			ExpiresAt: expiresAt,
			CreatedBy: createdBy,
			SealedKey: sealedKey,
		}); err != nil {
			return err
		}
		if revokeOthers {
			gone, err := repo.DeleteOtherRunnerTokens(ctx, runnerID, hash)
			if err != nil {
				return err
			}
			for _, t := range gone {
				if t.ExpiresAt.After(now) {
					revoked = append(revoked, t.Hash)
				}
			}
		}
		return nil
	}); err != nil {
		if errors.Is(err, ErrRunnerNotFound) || errors.Is(err, ErrTokenLimit) {
			return MintTokenResult{}, err
		}
		return MintTokenResult{}, fmt.Errorf("runnermgmt: insert token: %w", err)
	}
	s.recordRunner(ctx, orgID, "runner.token_create", runnerID, map[string]any{"hint": hint})
	for _, h := range revoked {
		s.invalidateAuthCache(ctx, h)
		s.disconnect(ctx, orgID, runnerID, h, msg.DisconnectReasonTokenRevoked)
	}
	if len(revoked) > 0 {
		s.recordRunner(ctx, orgID, "runner.token_revoke", runnerID, map[string]any{"count": len(revoked)})
	}
	return MintTokenResult{Token: tok, Hash: hash, Hint: hint, ExpiresAt: expiresAt}, nil
}

// ListTokens reads one page of runnerID's tokens, newest first; total is set
// on the first page only. Plaintext tokens are not stored; only hash + hint
// are visible.
func (s *Service) ListTokens(ctx context.Context, orgID, runnerID string, after *domain.RunnerPageKey, limit int) (tokens []domain.RunnerToken, more bool, total *int, err error) {
	err = s.withRepo(ctx, orgID, func(repo Repo) error {
		if err := requireRunnerExists(ctx, repo, runnerID); err != nil {
			return err
		}
		var err error
		tokens, more, total, err = pagecursor.Read(limit, after == nil,
			func(limit int) ([]domain.RunnerToken, error) {
				return repo.ListRunnerTokenPage(ctx, runnerID, after, limit)
			},
			func(limit int) (int, error) { return repo.CountRunnerTokens(ctx, runnerID, time.Time{}, limit) })
		return err
	})
	if err != nil && !errors.Is(err, ErrRunnerNotFound) {
		err = fmt.Errorf("runnermgmt: list tokens: %w", err)
	}
	return tokens, more, total, err
}

// RevokeToken deletes a token row by (runnerID, hash). 404s if the runner is
// missing or the hash does not match a row owned by that runner. The token's
// positive-auth cache entry (keyed by this same hash) is purged so the runner
// cannot reconnect with the revoked token during the cache window.
func (s *Service) RevokeToken(ctx context.Context, orgID, runnerID, hash string) error {
	if err := s.withRepo(ctx, orgID, func(repo Repo) error {
		if err := requireRunnerExists(ctx, repo, runnerID); err != nil {
			return err
		}
		if err := repo.DeleteRunnerToken(ctx, runnerID, hash); err != nil {
			if errors.Is(err, core.ErrNotFound) {
				return ErrTokenNotFound
			}
			return err
		}
		return nil
	}); err != nil {
		if errors.Is(err, ErrRunnerNotFound) || errors.Is(err, ErrTokenNotFound) {
			return err
		}
		return fmt.Errorf("runnermgmt: revoke token: %w", err)
	}
	s.invalidateAuthCache(ctx, hash)
	s.disconnect(ctx, orgID, runnerID, hash, msg.DisconnectReasonTokenRevoked)
	s.recordRunner(ctx, orgID, "runner.token_revoke", runnerID, nil)
	return nil
}
