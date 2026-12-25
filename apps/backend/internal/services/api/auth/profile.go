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
// required, a verified address stays in force until the link mailed to the new
// one is opened (PendingEmail, see VerifyEmail), so a typo locks nobody out;
// saving the address in force again cancels that. Nothing is saved when that
// link can't be sent (ErrEmailDeliveryFailed).
// gravatar=true points the avatar at the Gravatar for the email in force;
// gravatar=false clears it.
func (s *Service) UpdateProfile(ctx context.Context, sess core.Session, name, email string, gravatar bool, currentPassword string) (domain.User, error) {
	user, err := s.repo.GetUserByID(ctx, sess.UserID)
	if err != nil {
		return domain.User{}, fmt.Errorf("authsvc: update profile: user: %w", err)
	}
	user = s.livePendingEmail(user)

	email = util.NormalizeEmail(email)
	oldEmail, oldPending := user.Email, user.PendingEmail
	emailChanged := email != oldEmail && email != oldPending
	if emailChanged {
		if user.PasswordHash == nil {
			if !orgmgmt.SignedInRecently(sess, s.clock.Now()) {
				return domain.User{}, ErrSignInTooOld
			}
		} else if err := s.checkPassword(ctx, user, currentPassword); err != nil {
			return domain.User{}, err
		}
		if existing, err := s.repo.GetUserByEmail(ctx, email); err == nil && existing.ID != "" {
			return domain.User{}, ErrEmailTaken
		}
	}

	now := s.clock.Now().UTC()
	switch {
	case email == oldEmail:
		user.PendingEmail, user.PendingEmailExpiresAt = "", nil
	case !emailChanged: // already waiting for its link
	case s.access.RequireEmailVerification && user.EmailVerifiedAt != nil:
		expires := now.Add(magiclink.EmailVerificationTTL)
		user.PendingEmail, user.PendingEmailExpiresAt = email, &expires
	default:
		// The new address is unproven whether or not sign-in requires
		// verification; invites and single sign-on trust a verified one.
		user.Email, user.EmailVerifiedAt = email, nil
	}

	user.Name = strings.TrimSpace(name)
	user.Image = nil
	if gravatar {
		url := gravatarURL(user.Email)
		user.Image = &url
	}
	user.UpdatedAt = now

	if emailChanged && s.access.RequireEmailVerification {
		if err := s.sendVerification(ctx, "update profile", user.ID, email); err != nil {
			return domain.User{}, err
		}
	}
	if err := s.repo.UpdateUserProfile(ctx, user); err != nil {
		return domain.User{}, fmt.Errorf("authsvc: update profile: %w", err)
	}
	if user.PendingEmail != oldPending {
		if err := s.repo.SetUserPendingEmail(ctx, user); err != nil {
			return domain.User{}, fmt.Errorf("authsvc: update profile: pending email: %w", err)
		}
	}

	if emailChanged {
		// Best effort: the change is saved, and a relay that's down (or no
		// SMTP at all) shouldn't fail it.
		if err := s.sender.SendEmailChanged(ctx, oldEmail, email, user.PendingEmail != ""); err != nil && !errors.Is(err, magiclink.ErrEmailDisabled) {
			slog.Default().Warn("authsvc: update profile: notify previous address", "err", err)
		}
	}
	return user, nil
}

// livePendingEmail is user without a pending email whose link has expired.
func (s *Service) livePendingEmail(user domain.User) domain.User {
	if user.PendingEmailExpiresAt != nil && !s.clock.Now().Before(*user.PendingEmailExpiresAt) {
		user.PendingEmail, user.PendingEmailExpiresAt = "", nil
	}
	return user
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
