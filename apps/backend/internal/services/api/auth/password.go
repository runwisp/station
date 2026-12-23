package authsvc

import (
	"context"
	"fmt"
	"time"

	"github.com/runwisp/station-backend/internal/auth/password"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/util"
)

// ForgotPassword issues a reset email if the address belongs to a user.
// Always returns nil to avoid leaking which addresses are registered.
func (s *Service) ForgotPassword(ctx context.Context, email string) error {
	email = util.NormalizeEmail(email)
	user, err := s.repo.GetUserByEmail(ctx, email)
	if err != nil || user.ID == "" {
		return nil
	}
	dashURL := s.dash.Get()
	if !s.access.SMTPEnabled || dashURL == "" || ((s.passwordLoginDisabled() || s.ssoOnly(user)) && !s.operatorWhilePaused(ctx, user.ID)) || !s.mailAllowed(ctx, email) {
		return nil
	}
	s.mailLater(ctx, func(ctx context.Context) error { return s.sender.SendPasswordReset(ctx, email, dashURL) })
	return nil
}

// maxMails per address per mailWindow, shared by the reset, verification
// and account-exists emails anyone can ask the station to send. The per-IP
// limits alone let many IPs flood one inbox through the operator's relay.
const (
	maxMails   = 5
	mailWindow = time.Hour
)

// mailAllowed counts one unsolicited email to address. Over the limit the
// caller skips the send and answers as if it went out.
func (s *Service) mailAllowed(ctx context.Context, address string) bool {
	if s.attempts == nil {
		return true
	}
	ok, _, err := s.attempts.Allow(ctx, address, "mail", maxMails, mailWindow)
	return ok || err != nil
}

// mailTimeout bounds an email sent after its request answered.
const mailTimeout = time.Minute

// mailLater sends an email after the request answers, so its response takes
// as long for an address with an account (an SMTP round trip) as for one
// without: the timing can't tell which addresses are registered. The error
// is dropped for the same reason.
func (s *Service) mailLater(ctx context.Context, send func(context.Context) error) {
	ctx = context.WithoutCancel(ctx)
	s.mails.Go(func() {
		ctx, cancel := context.WithTimeout(ctx, mailTimeout)
		defer cancel()
		_ = send(ctx)
	})
}

// ResendVerification emails a fresh verification link to an unverified
// user. Always returns nil to avoid leaking which addresses are registered.
func (s *Service) ResendVerification(ctx context.Context, email string) error {
	email = util.NormalizeEmail(email)
	user, err := s.repo.GetUserByEmail(ctx, email)
	if err != nil || user.ID == "" || user.EmailVerifiedAt != nil || !s.access.SMTPEnabled || !s.mailAllowed(ctx, email) {
		return nil
	}
	s.mailLater(ctx, func(ctx context.Context) error {
		return s.sendVerification(ctx, "resend verification", user.ID, email)
	})
	return nil
}

// ResetPassword consumes a reset token (single-use), updates the password,
// and revokes every session for the user. It starts no session and leaves
// two-factor sign-in on: a mailbox is no second factor, so signing in with
// the new password still asks for a code.
func (s *Service) ResetPassword(ctx context.Context, email, token, newPassword string) error {
	email = util.NormalizeEmail(email)

	if err := s.sender.VerifyPasswordReset(ctx, email, token); err != nil {
		return ErrInvalidToken
	}

	user, err := s.repo.GetUserByEmail(ctx, email)
	if err != nil || user.ID == "" || (s.ssoOnly(user) && !s.operatorWhilePaused(ctx, user.ID)) {
		return ErrInvalidToken
	}

	// The reset link reached this inbox, which proves the address too.
	return s.setPassword(ctx, user, newPassword, true)
}

// SetPassword replaces the password of the user with email without any
// token. It backs `station reset-password` for operators with shell access
// on installs without SMTP.
func (s *Service) SetPassword(ctx context.Context, email, newPassword string) error {
	user, err := s.repo.GetUserByEmail(ctx, util.NormalizeEmail(email))
	if err != nil || user.ID == "" {
		return fmt.Errorf("authsvc: no user with email %q", email)
	}
	// The operator vouches for the account, so it's verified too.
	return s.setPassword(ctx, user, newPassword, true)
}

// ChangePassword replaces the caller's password after checking the current
// one. Every session is revoked; the returned session ID replaces the
// caller's, so only this browser stays signed in.
func (s *Service) ChangePassword(ctx context.Context, sess core.Session, current, newPassword string) (string, error) {
	user, err := s.repo.GetUserByID(ctx, sess.UserID)
	if err != nil {
		return "", fmt.Errorf("authsvc: change password: user: %w", err)
	}
	if err := s.checkPassword(ctx, user, current); err != nil {
		return "", err
	}
	if err := s.setPassword(ctx, user, newPassword, false); err != nil {
		return "", err
	}
	sid, err := s.sessions.Create(ctx, user, sess.ActiveOrgID, sess.IP, sess.UserAgent, sess.Permissions)
	if err != nil {
		return "", fmt.Errorf("authsvc: change password: session: %w", err)
	}
	return sid, nil
}

// checkPassword confirms a signed-in user by their password, counting the
// attempt against their account.
func (s *Service) checkPassword(ctx context.Context, user domain.User, pw string) error {
	if err := password.Throttle(ctx, s.attempts, user.ID); err != nil {
		return err
	}
	if user.PasswordHash == nil || password.Check(*user.PasswordHash, pw) != nil {
		return ErrInvalidCredentials
	}
	return nil
}

// setPassword stores a new password hash and revokes every session.
// verifyEmail also stamps an unverified email verified, for callers that
// proved the inbox.
func (s *Service) setPassword(ctx context.Context, user domain.User, newPassword string, verifyEmail bool) error {
	hash, err := password.Hash(newPassword)
	if err != nil {
		return fmt.Errorf("authsvc: set password: hash: %w", err)
	}
	// A password set is the recovery path after a compromise; API tokens the
	// attacker minted must die with the old credential, in every org. Revoke
	// them and the sessions before changing the hash: a failure part-way
	// leaves the old password in place rather than a new password whose old
	// tokens still work.
	if err := s.repo.DeleteAPITokensByCreatorAll(ctx, user.ID); err != nil {
		return fmt.Errorf("authsvc: set password: revoke api tokens: %w", err)
	}
	if err := s.sessions.RevokeAllForUser(ctx, user.ID); err != nil {
		return fmt.Errorf("authsvc: set password: revoke: %w", err)
	}
	now := s.clock.Now().UTC()
	if err := s.repo.UpdateUserPasswordHash(ctx, user.ID, hash, now); err != nil {
		return fmt.Errorf("authsvc: set password: update: %w", err)
	}
	if verifyEmail && user.EmailVerifiedAt == nil {
		if err := s.repo.UpdateUserEmailVerified(ctx, user.ID, user.Email, now); err != nil {
			return fmt.Errorf("authsvc: set password: verify email: %w", err)
		}
	}
	return nil
}
