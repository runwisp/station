package authsvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/runwisp/station-backend/internal/auth/password"
	"github.com/runwisp/station-backend/internal/auth/totp"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/config"
	"github.com/runwisp/station-backend/internal/platform/dashurl"
	"github.com/runwisp/station-backend/internal/util"
)

// Two-factor sign-in errors.
var (
	// ErrTwoFactorRequired: the password was right and the account also needs
	// a code. Nothing was started: the caller signs in again with one.
	ErrTwoFactorRequired = errors.New("authsvc: two-factor code required")
	// ErrInvalidCode: a wrong, expired or already used code.
	ErrInvalidCode = errors.New("authsvc: invalid two-factor code")
	// ErrTwoFactorUnreadable: the authenticator secret was sealed under
	// another RUNWISP_AUTH_SECRET_KEY; only recovery codes still work.
	ErrTwoFactorUnreadable = errors.New("authsvc: two-factor secret unreadable")
	ErrTwoFactorOn         = errors.New("authsvc: two-factor sign-in is already on")
	ErrTwoFactorOff        = errors.New("authsvc: two-factor sign-in is off")
	ErrTwoFactorNoPassword = errors.New("authsvc: two-factor sign-in needs a password")
	ErrSetupExpired        = errors.New("authsvc: two-factor setup expired")
)

// TwoFactorRepo is the user_two_factor side of Repo.
type TwoFactorRepo interface {
	// GetTwoFactor returns core.ErrNotFound while two-factor sign-in is off.
	GetTwoFactor(ctx context.Context, userID string) (domain.TwoFactor, error)
	// InsertTwoFactor reports false when it was already on.
	InsertTwoFactor(ctx context.Context, userID string, tf domain.TwoFactor, codeHashes []string, now time.Time) (bool, error)
	// UseTwoFactorStep and UseRecoveryCode spend a code. They report false
	// when it was spent already, so of two concurrent uses one wins.
	UseTwoFactorStep(ctx context.Context, userID string, step int64) (bool, error)
	UseRecoveryCode(ctx context.Context, userID, codeHash string) (bool, error)
	// ReplaceRecoveryCodes and DeleteTwoFactor report false when it was off.
	ReplaceRecoveryCodes(ctx context.Context, userID string, codeHashes []string) (bool, error)
	DeleteTwoFactor(ctx context.Context, userID string) (bool, error)
}

// checkSecondFactor asks a user with two-factor sign-in for their code, once
// their password was right. Every password sign-in goes through it; single
// sign-on doesn't, as the second factor is the provider's to ask for there.
// Any failure to tell refuses the sign-in.
func (s *Service) checkSecondFactor(ctx context.Context, userID, code string) error {
	tf, err := s.repo.GetTwoFactor(ctx, userID)
	if errors.Is(err, core.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("authsvc: two-factor: %w", err)
	}
	code = totp.Normalize(code)
	if code == "" {
		return ErrTwoFactorRequired
	}
	// Per account whatever the browser: device tokens (see throttleKey) are
	// handed to anyone who signed in with the password alone before this was
	// turned on. User IDs hold no NUL, so this never shares the password count.
	if err := password.Throttle(ctx, s.attempts, "code\x00"+userID); err != nil {
		return err
	}

	var used bool
	if totp.IsCode(code) {
		secret, oerr := s.openTwoFactor(tf.Secret)
		if oerr != nil {
			slog.Default().Warn("authsvc: a two-factor secret doesn't open; was RUNWISP_AUTH_SECRET_KEY changed?", "userId", userID, "err", oerr)
			return ErrTwoFactorUnreadable
		}
		step, ok, merr := totp.Match(secret, code, s.clock.Now(), tf.LastStep)
		if merr != nil {
			return fmt.Errorf("authsvc: two-factor: %w", merr)
		}
		if !ok {
			return ErrInvalidCode
		}
		used, err = s.repo.UseTwoFactorStep(ctx, userID, step)
	} else {
		used, err = s.repo.UseRecoveryCode(ctx, userID, totp.HashRecoveryCode(code))
	}
	if err != nil {
		return fmt.Errorf("authsvc: two-factor: use code: %w", err)
	}
	if !used {
		return ErrInvalidCode
	}
	return nil
}

// TwoFactor reports whether userID has two-factor sign-in on, and how many
// recovery codes they have left.
func (s *Service) TwoFactor(ctx context.Context, userID string) (on bool, recoveryCodesLeft int, err error) {
	tf, err := s.repo.GetTwoFactor(ctx, userID)
	switch {
	case errors.Is(err, core.ErrNotFound):
		return false, 0, nil
	case err != nil:
		return false, 0, fmt.Errorf("authsvc: two-factor: %w", err)
	}
	return true, tf.RecoveryCodesLeft, nil
}

// twoFactorSetupTTL is how long a started setup can be confirmed.
const twoFactorSetupTTL = 10 * time.Minute

// twoFactorSetup is a started setup, sealed into the token the browser hands
// back with the first code. Nothing is stored until then, so an abandoned
// setup leaves nothing behind.
type twoFactorSetup struct {
	UserID string `json:"u"`
	Secret string `json:"s"`
	Exp    int64  `json:"x"`
}

// TwoFactorSetup is what the user adds to their authenticator app.
type TwoFactorSetup struct {
	Token  string
	Secret string
	URI    string
}

// StartTwoFactor checks the caller's password and draws a secret; it takes
// effect once EnableTwoFactor sees a code from it. The password is asked so
// that a stolen session can't lock the owner out with the thief's phone.
func (s *Service) StartTwoFactor(ctx context.Context, sess core.Session, pw string) (TwoFactorSetup, error) {
	user, err := s.confirmUser(ctx, sess, pw)
	if err != nil {
		return TwoFactorSetup{}, err
	}
	if on, _, err := s.TwoFactor(ctx, user.ID); err != nil {
		return TwoFactorSetup{}, err
	} else if on {
		return TwoFactorSetup{}, ErrTwoFactorOn
	}
	secret := totp.NewSecret()
	raw, err := json.Marshal(twoFactorSetup{UserID: user.ID, Secret: secret, Exp: s.clock.Now().Add(twoFactorSetupTTL).Unix()})
	if err != nil {
		return TwoFactorSetup{}, fmt.Errorf("authsvc: two-factor setup: %w", err)
	}
	token, err := s.sealTwoFactor(string(raw))
	if err != nil {
		return TwoFactorSetup{}, err
	}
	return TwoFactorSetup{Token: token, Secret: secret, URI: totp.URI(s.twoFactorIssuer(ctx), user.Email, secret)}, nil
}

// EnableTwoFactor turns two-factor sign-in on once code shows the app has the
// secret, and returns the recovery codes, which are never shown again. The
// user's other sessions end: they may have been started with a stolen
// password alone.
func (s *Service) EnableTwoFactor(ctx context.Context, sess core.Session, token, code string) ([]string, error) {
	raw, err := s.openTwoFactor(token)
	if err != nil {
		return nil, ErrSetupExpired
	}
	var setup twoFactorSetup
	now := s.clock.Now().UTC()
	if err := json.Unmarshal([]byte(raw), &setup); err != nil || setup.UserID != sess.UserID || now.Unix() > setup.Exp {
		return nil, ErrSetupExpired
	}
	step, ok, err := totp.Match(setup.Secret, totp.Normalize(code), now, 0)
	if err != nil {
		return nil, fmt.Errorf("authsvc: enable two-factor: %w", err)
	}
	if !ok {
		return nil, ErrInvalidCode
	}
	sealed, err := s.sealTwoFactor(setup.Secret)
	if err != nil {
		return nil, err
	}
	// Before the insert: a failure leaves two-factor off, not on with
	// recovery codes nobody saw.
	if err := s.sessions.RevokeOthers(ctx, sess.ID); err != nil {
		return nil, fmt.Errorf("authsvc: enable two-factor: %w", err)
	}
	codes, hashes := newRecoveryCodes()
	inserted, err := s.repo.InsertTwoFactor(ctx, sess.UserID, domain.TwoFactor{Secret: sealed, LastStep: step}, hashes, now)
	if err != nil {
		return nil, fmt.Errorf("authsvc: enable two-factor: %w", err)
	}
	if !inserted {
		return nil, ErrTwoFactorOn
	}
	return codes, nil
}

// NewRecoveryCodes replaces the caller's recovery codes, used or not, after
// checking their password.
func (s *Service) NewRecoveryCodes(ctx context.Context, sess core.Session, pw string) ([]string, error) {
	user, err := s.confirmUser(ctx, sess, pw)
	if err != nil {
		return nil, err
	}
	codes, hashes := newRecoveryCodes()
	replaced, err := s.repo.ReplaceRecoveryCodes(ctx, user.ID, hashes)
	if err != nil {
		return nil, fmt.Errorf("authsvc: recovery codes: %w", err)
	}
	if !replaced {
		return nil, ErrTwoFactorOff
	}
	return codes, nil
}

// DisableTwoFactor turns two-factor sign-in off after checking the caller's
// password.
func (s *Service) DisableTwoFactor(ctx context.Context, sess core.Session, pw string) error {
	user, err := s.confirmUser(ctx, sess, pw)
	if err != nil {
		return err
	}
	if _, err := s.repo.DeleteTwoFactor(ctx, user.ID); err != nil {
		return fmt.Errorf("authsvc: disable two-factor: %w", err)
	}
	return nil
}

// ResetTwoFactor turns two-factor sign-in off for the user with email. It
// backs `station reset-two-factor`, for someone who lost both their phone and
// their recovery codes.
func (s *Service) ResetTwoFactor(ctx context.Context, email string) error {
	user, err := s.repo.GetUserByEmail(ctx, util.NormalizeEmail(email))
	if err != nil || user.ID == "" {
		return fmt.Errorf("authsvc: no user with email %q", email)
	}
	was, err := s.repo.DeleteTwoFactor(ctx, user.ID)
	if err != nil {
		return fmt.Errorf("authsvc: reset two-factor: %w", err)
	}
	if !was {
		return ErrTwoFactorOff
	}
	return nil
}

// confirmUser is the fresh proof of identity every two-factor change needs:
// the caller's password, as for deleting the account. An account without one
// signs in through single sign-on only and has no two-factor sign-in.
func (s *Service) confirmUser(ctx context.Context, sess core.Session, pw string) (domain.User, error) {
	user, err := s.repo.GetUserByID(ctx, sess.UserID)
	if err != nil {
		return domain.User{}, fmt.Errorf("authsvc: two-factor: user: %w", err)
	}
	if user.PasswordHash == nil {
		return domain.User{}, ErrTwoFactorNoPassword
	}
	return user, s.checkPassword(ctx, user, pw)
}

// twoFactorIssuer names this station in the authenticator app, by host so two
// stations don't look the same there.
func (s *Service) twoFactorIssuer(ctx context.Context) string {
	base := s.dash.Get()
	if base == "" {
		base = dashurl.RequestOrigin(ctx)
	}
	// The otpauth format allows no colon in it, which an IPv6 host has.
	if u, err := url.Parse(base); err == nil && u.Hostname() != "" && !strings.Contains(u.Hostname(), ":") {
		return "RunWisp " + u.Hostname()
	}
	return "RunWisp Station"
}

func (s *Service) sealTwoFactor(plain string) (string, error) {
	box, err := config.TwoFactorBox(s.cfg.SecretKey)
	if err != nil {
		return "", fmt.Errorf("authsvc: two-factor: %w", err)
	}
	return box.Seal(plain)
}

func (s *Service) openTwoFactor(sealed string) (string, error) {
	box, err := config.TwoFactorBox(s.cfg.SecretKey)
	if err != nil {
		return "", fmt.Errorf("authsvc: two-factor: %w", err)
	}
	return box.Open(sealed)
}

// newRecoveryCodes returns a fresh set and the hashes to store of it.
func newRecoveryCodes() (codes, hashes []string) {
	codes = totp.NewRecoveryCodes()
	for _, c := range codes {
		hashes = append(hashes, totp.HashRecoveryCode(c))
	}
	return codes, hashes
}
