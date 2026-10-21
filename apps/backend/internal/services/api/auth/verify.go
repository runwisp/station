package authsvc

import (
	"context"
	"fmt"

	"github.com/runwisp/station-backend/internal/util"
)

// VerifyEmail consumes an email-verification token (single-use) and stamps
// the user's email_verified_at column.
func (s *Service) VerifyEmail(ctx context.Context, email, token string) error {
	email = util.NormalizeEmail(email)

	user, err := s.repo.GetUserByEmail(ctx, email)
	if err != nil || user.ID == "" {
		return ErrInvalidToken
	}
	if err := s.sender.VerifyEmailToken(ctx, user.ID, email, token); err != nil {
		return ErrInvalidToken
	}

	now := s.clock.Now().UTC()
	if err := s.repo.UpdateUserEmailVerified(ctx, user.ID, email, now); err != nil {
		return fmt.Errorf("authsvc: verify email: update: %w", err)
	}
	return nil
}
