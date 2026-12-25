package authsvc

import (
	"context"
	"errors"
	"fmt"

	"github.com/runwisp/station-backend/internal/auth/magiclink"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/util"
)

// VerifyEmail consumes an email-verification token (single-use). For the
// account's address it stamps email_verified_at; for the one it is changing to
// (see UpdateProfile) it moves the account there, or returns ErrEmailTaken when
// another account got the address in the meantime.
func (s *Service) VerifyEmail(ctx context.Context, email, token string) error {
	email = util.NormalizeEmail(email)
	now := s.clock.Now().UTC()

	// The token names its account: several may be changing to one address.
	row, err := s.repo.GetVerificationByValueHash(ctx, magiclink.TokenHash(token), now)
	if err != nil {
		return ErrInvalidToken
	}
	userID, tokenEmail, ok := magiclink.ParseVerifyIdentifier(row.Identifier)
	if !ok || tokenEmail != email {
		return ErrInvalidToken
	}
	user, err := s.repo.GetUserByID(ctx, userID)
	if err != nil || (user.Email != email && user.PendingEmail != email) {
		return ErrInvalidToken
	}
	if err := s.sender.VerifyEmailToken(ctx, user.ID, email, token); err != nil {
		return ErrInvalidToken
	}

	if user.Email == email {
		if err := s.repo.UpdateUserEmailVerified(ctx, user.ID, email, now); err != nil {
			return fmt.Errorf("authsvc: verify email: update: %w", err)
		}
		return nil
	}
	image := user.Image
	if image != nil && *image == gravatarURL(user.Email) {
		url := gravatarURL(email)
		image = &url
	}
	switch err := s.repo.ApplyUserPendingEmail(ctx, user.ID, email, image, now); {
	case errors.Is(err, core.ErrConflict):
		return ErrEmailTaken
	case errors.Is(err, core.ErrNotFound): // cancelled meanwhile
		return ErrInvalidToken
	case err != nil:
		return fmt.Errorf("authsvc: verify email: change: %w", err)
	}
	return nil
}
