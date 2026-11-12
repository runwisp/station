package authsvc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/runwisp/station-backend/internal/auth/magiclink"
	"github.com/runwisp/station-backend/internal/auth/password"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/services/api/orgmgmt"
	"github.com/runwisp/station-backend/internal/util"
)

// UpdateProfile rewrites the caller's name, email and avatar. Changing the
// email needs the current password, so a hijacked session can't take over the
// account through a password reset to a new address; a user without one (single
// sign-on) needs a session that signed in within orgmgmt.RecentSignIn instead
// (ErrSignInTooOld). When verification is
// required the new address starts unverified and gets a verification email.
// gravatar=true points the avatar at the Gravatar for the (new) email;
// gravatar=false clears it.
func (s *Service) UpdateProfile(ctx context.Context, sess core.Session, name, email string, gravatar bool, currentPassword string) (domain.User, error) {
	user, err := s.repo.GetUserByID(ctx, sess.UserID)
	if err != nil {
		return domain.User{}, fmt.Errorf("authsvc: update profile: user: %w", err)
	}

	email = util.NormalizeEmail(email)
	oldEmail := user.Email
	emailChanged := email != oldEmail
	if emailChanged {
		if user.PasswordHash == nil {
			if !orgmgmt.SignedInRecently(sess, s.clock.Now()) {
				return domain.User{}, ErrSignInTooOld
			}
		} else if err := password.Throttle(ctx, s.attempts, user.ID); err != nil {
			return domain.User{}, err
		} else if password.Check(*user.PasswordHash, currentPassword) != nil {
			return domain.User{}, ErrInvalidCredentials
		}
		if existing, err := s.repo.GetUserByEmail(ctx, email); err == nil && existing.ID != "" {
			return domain.User{}, ErrEmailTaken
		}
		// The new address is unproven whether or not sign-in requires
		// verification; invites and single sign-on trust a verified one.
		user.EmailVerifiedAt = nil
	}

	user.Name = strings.TrimSpace(name)
	user.Email = email
	user.Image = nil
	if gravatar {
		url := gravatarURL(email)
		user.Image = &url
	}
	user.UpdatedAt = s.clock.Now().UTC()
	if err := s.repo.UpdateUserProfile(ctx, user); err != nil {
		return domain.User{}, fmt.Errorf("authsvc: update profile: %w", err)
	}

	if emailChanged {
		// Best effort: the change is saved, and a relay that's down (or no
		// SMTP at all) shouldn't fail it.
		if err := s.sender.SendEmailChanged(ctx, oldEmail, email); err != nil && !errors.Is(err, magiclink.ErrEmailDisabled) {
			slog.Default().Warn("authsvc: update profile: notify previous address", "err", err)
		}
	}
	if emailChanged && s.access.RequireEmailVerification {
		if err := s.sendVerification(ctx, "update profile", user.ID, email); err != nil {
			return user, err
		}
	}
	return user, nil
}

// gravatarURL is the Gravatar avatar for email. d=identicon gives addresses
// without a Gravatar a generated image instead of a broken one.
func gravatarURL(email string) string {
	sum := sha256.Sum256([]byte(util.NormalizeEmail(email)))
	return "https://gravatar.com/avatar/" + hex.EncodeToString(sum[:]) + "?d=identicon"
}

// sendVerification emails a verification link to email; op prefixes errors.
// sendAccountExists mails the "someone tried to sign up as you" note, failing
// the same way sendVerification does so a taken address isn't told apart.
func (s *Service) sendAccountExists(ctx context.Context, email string) error {
	dashURL := s.dash.Get()
	if dashURL == "" {
		return fmt.Errorf("authsvc: signup: %w: dash URL not configured", ErrEmailDeliveryFailed)
	}
	if err := s.sender.SendAccountExists(ctx, email, dashURL); err != nil {
		return fmt.Errorf("authsvc: signup: %w: %w", ErrEmailDeliveryFailed, err)
	}
	return nil
}

func (s *Service) sendVerification(ctx context.Context, op, userID, email string) error {
	dashURL := s.dash.Get()
	if dashURL == "" {
		return fmt.Errorf("authsvc: %s: %w: dash URL not configured", op, ErrEmailDeliveryFailed)
	}
	if err := s.sender.SendEmailVerification(ctx, userID, email, dashURL); err != nil {
		if errors.Is(err, magiclink.ErrEmailDisabled) {
			return fmt.Errorf("authsvc: %s: %w: SMTP disabled", op, ErrEmailDeliveryFailed)
		}
		return fmt.Errorf("authsvc: %s: %w: %w", op, ErrEmailDeliveryFailed, err)
	}
	return nil
}
