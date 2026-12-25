package authsvc

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/auth/password"
	"github.com/runwisp/station-backend/internal/auth/totp"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/config"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/testutil"
)

const (
	tfEmail = "a@b.c"
	tfPass  = "hunter2!"
)

// tfEnv is a service with one signed-in user who has two-factor sign-in on.
type tfEnv struct {
	*testing.T
	svc      *Service
	repo     *fakeRepo
	sender   *fakeSender
	sessions *testutil.Sessions
	clock    *timex.FakeClock
	sess     core.Session // the one it was turned on from
	secret   string
	recovery []string
}

func newTFEnv(t *testing.T) *tfEnv {
	t.Helper()
	t.Parallel() // bcrypt makes these slow
	svc, repo, sender, sessions, _ := newSvc(t, "")
	e := &tfEnv{T: t, svc: svc, repo: repo, sender: sender, sessions: sessions, clock: timex.NewFakeAt(time.Now())}
	svc.clock = e.clock
	signup, err := svc.Signup(context.Background(), tfEmail, tfPass, "A", "", "", "", testSetup)
	if err != nil {
		t.Fatal(err)
	}
	e.sess = sessions.All()[signup.SessionID]
	setup, err := svc.StartTwoFactor(context.Background(), e.sess, tfPass)
	if err != nil {
		t.Fatal(err)
	}
	e.secret = setup.Secret
	if e.recovery, err = svc.EnableTwoFactor(context.Background(), e.sess, setup.Token, e.code()); err != nil {
		t.Fatal(err)
	}
	return e
}

// code is what the authenticator app shows now.
func (e *tfEnv) code() string {
	e.Helper()
	code, err := totp.Code(e.secret, totp.Step(e.clock.Now()))
	if err != nil {
		e.Fatal(err)
	}
	return code
}

// nextCode waits for a code that wasn't used yet.
func (e *tfEnv) nextCode() string {
	e.clock.Advance(30 * time.Second)
	return e.code()
}

// wrongCode is a six-digit code that isn't valid anywhere near now.
func (e *tfEnv) wrongCode() string {
	for _, c := range []string{"000000", "111111", "222222", "333333"} {
		if _, ok, _ := totp.Match(e.secret, c, e.clock.Now(), 0); !ok {
			return c
		}
	}
	e.Fatal("no wrong code")
	return ""
}

// login signs in and fails the test unless it ends with want; a refusal must
// give no session, no device token and no user.
func (e *tfEnv) login(pw, code string, want error) LoginResult {
	e.Helper()
	before := len(e.sessions.All())
	res, err := e.svc.Login(context.Background(), tfEmail, pw, code, "", "", "")
	if !errors.Is(err, want) {
		e.Fatalf("login with code %q: err = %v, want %v", code, err, want)
	}
	if want == nil {
		if _, ok := e.sessions.All()[res.SessionID]; !ok {
			e.Fatal("login gave no session")
		}
		return res
	}
	if len(e.sessions.All()) != before || res.SessionID != "" || res.Device != "" || res.User.ID != "" {
		e.Fatalf("refused login left something behind: %+v", res)
	}
	return res
}

func TestTwoFactorLogin(t *testing.T) {
	e := newTFEnv(t)
	// The code that turned it on is spent too.
	e.login(tfPass, e.code(), ErrInvalidCode)
	e.login(tfPass, "", ErrTwoFactorRequired)
	e.login(tfPass, " - ", ErrTwoFactorRequired)
	e.login(tfPass, e.wrongCode(), ErrInvalidCode)

	code := e.nextCode()
	// A wrong password says nothing about two-factor and spends no code.
	e.login("wrong", "", ErrInvalidCredentials)
	e.login("wrong", code, ErrInvalidCredentials)
	e.login(tfPass, code, nil)
	e.login(tfPass, code, ErrInvalidCode)

	// Once a later code was used, an earlier one is no good either.
	early := e.nextCode()
	e.login(tfPass, e.nextCode(), nil)
	e.login(tfPass, early, ErrInvalidCode)
}

func TestTwoFactorRecoveryCodesWorkOnce(t *testing.T) {
	e := newTFEnv(t)
	if len(e.recovery) != 10 {
		t.Fatalf("recovery codes = %d", len(e.recovery))
	}
	for _, hash := range e.repo.TwoFactor[e.sess.UserID].RecoveryCodes {
		for _, code := range e.recovery {
			if hash == code || hash == totp.Normalize(code) {
				t.Fatal("a recovery code is stored as is")
			}
		}
	}
	if strings.Contains(e.repo.TwoFactor[e.sess.UserID].Secret, e.secret) {
		t.Fatal("the secret is stored as is")
	}

	e.login(tfPass, strings.ToUpper(strings.ReplaceAll(e.recovery[0], "-", " ")), nil)
	e.login(tfPass, e.recovery[0], ErrInvalidCode)
	if on, left, err := e.svc.TwoFactor(context.Background(), e.sess.UserID); !on || left != 9 || err != nil {
		t.Errorf("status = %v, %d, %v", on, left, err)
	}

	fresh, err := e.svc.NewRecoveryCodes(context.Background(), e.sess, tfPass)
	if err != nil {
		t.Fatal(err)
	}
	e.login(tfPass, e.recovery[1], ErrInvalidCode)
	e.login(tfPass, fresh[0], nil)
}

// Whoever has the password gets password.MaxAttempts guesses at the code,
// whatever browser they come from, and the owner's password isn't blocked by
// them in turn.
func TestTwoFactorCodeGuessesThrottled(t *testing.T) {
	e := newTFEnv(t)
	ctx := context.Background()
	device := e.login(tfPass, e.nextCode(), nil).Device
	e.svc.SetPasswordLimiter(memstate.NewRateLimiter(nil))

	// The browser's own token frees it from the address's password limit,
	// not from this one; nor does alternating with recovery codes.
	for i := range password.MaxAttempts {
		code, dev := e.wrongCode(), device
		if i%2 == 0 {
			code, dev = "aaaa-aaaa-aaaa-aaaa", ""
		}
		if _, err := e.svc.Login(ctx, tfEmail, tfPass, code, "", "", dev); !errors.Is(err, ErrInvalidCode) {
			t.Fatalf("guess %d: err = %v", i, err)
		}
	}
	for _, code := range []string{e.nextCode(), e.recovery[0]} {
		if _, err := e.svc.Login(ctx, tfEmail, tfPass, code, "", "", device); !errors.Is(err, password.ErrTooManyAttempts) {
			t.Errorf("after the limit: err = %v, want ErrTooManyAttempts", err)
		}
	}
	if _, err := e.svc.Login(ctx, tfEmail, tfPass, "", "", "", device); !errors.Is(err, ErrTwoFactorRequired) {
		t.Errorf("password step: err = %v, want ErrTwoFactorRequired", err)
	}
	if err := e.svc.DisableTwoFactor(ctx, e.sess, tfPass); err != nil {
		t.Errorf("a signed-in owner can't confirm their password: %v", err)
	}
}

// A mailbox is no second factor: nothing an emailed link does skips the code.
func TestTwoFactorSurvivesEmailedLinks(t *testing.T) {
	e := newTFEnv(t)
	ctx := context.Background()
	e.sender.verifyOK = true

	if err := e.svc.ResetPassword(ctx, tfEmail, "token", "newpw!!!"); err != nil {
		t.Fatal(err)
	}
	if n := len(e.sessions.All()); n != 0 {
		t.Fatalf("a password reset left %d sessions", n)
	}
	e.login("newpw!!!", "", ErrTwoFactorRequired)

	e.repo.verifyLink(e.sess.UserID, tfEmail, "token")
	if err := e.svc.VerifyEmail(ctx, tfEmail, "token"); err != nil {
		t.Fatal(err)
	}
	if n := len(e.sessions.All()); n != 0 {
		t.Fatalf("email verification left %d sessions", n)
	}
	e.login("newpw!!!", "", ErrTwoFactorRequired)

	// Neither does the operator's reset-password, nor signing up again.
	if err := e.svc.SetPassword(ctx, tfEmail, "operator-pw"); err != nil {
		t.Fatal(err)
	}
	e.login("operator-pw", "", ErrTwoFactorRequired)
	if res, err := e.svc.Signup(ctx, tfEmail, "other-pw!", "B", "", "", "", testSetup); err == nil || res.SessionID != "" {
		t.Fatalf("signing up with a taken address = %+v, %v", res, err)
	}
	e.login("operator-pw", e.nextCode(), nil)
}

func TestTwoFactorChangesNeedThePassword(t *testing.T) {
	e := newTFEnv(t)
	ctx := context.Background()
	if err := e.svc.DisableTwoFactor(ctx, e.sess, "wrong"); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("disable: err = %v", err)
	}
	if _, err := e.svc.NewRecoveryCodes(ctx, e.sess, "wrong"); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("new codes: err = %v", err)
	}
	// Nor can a second setup replace the one that is on.
	if _, err := e.svc.StartTwoFactor(ctx, e.sess, tfPass); !errors.Is(err, ErrTwoFactorOn) {
		t.Errorf("start while on: err = %v", err)
	}
	e.login(tfPass, e.recovery[0], nil)

	if err := e.svc.DisableTwoFactor(ctx, e.sess, tfPass); err != nil {
		t.Fatal(err)
	}
	e.login(tfPass, "", nil)
	if _, err := e.svc.StartTwoFactor(ctx, e.sess, "wrong"); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("start: err = %v", err)
	}
	if _, err := e.svc.NewRecoveryCodes(ctx, e.sess, tfPass); !errors.Is(err, ErrTwoFactorOff) {
		t.Errorf("new codes while off: err = %v", err)
	}
}

func TestEnableTwoFactor(t *testing.T) {
	e := newTFEnv(t)
	ctx := context.Background()
	if err := e.svc.DisableTwoFactor(ctx, e.sess, tfPass); err != nil {
		t.Fatal(err)
	}
	stolen := e.login(tfPass, "", nil)
	start := func() TwoFactorSetup {
		t.Helper()
		setup, err := e.svc.StartTwoFactor(ctx, e.sess, tfPass)
		if err != nil {
			t.Fatal(err)
		}
		e.secret = setup.Secret
		return setup
	}

	setup := start()
	if !strings.HasPrefix(setup.URI, "otpauth://totp/") || !strings.Contains(setup.URI, setup.Secret) {
		t.Errorf("uri = %q", setup.URI)
	}
	if _, err := e.svc.EnableTwoFactor(ctx, e.sess, setup.Token, e.wrongCode()); !errors.Is(err, ErrInvalidCode) {
		t.Errorf("wrong code: err = %v", err)
	}
	other := core.Session{ID: "s2", UserID: "u2"}
	if _, err := e.svc.EnableTwoFactor(ctx, other, setup.Token, e.code()); !errors.Is(err, ErrSetupExpired) {
		t.Errorf("another user's setup: err = %v", err)
	}
	if _, err := e.svc.EnableTwoFactor(ctx, e.sess, setup.Token+"x", e.code()); !errors.Is(err, ErrSetupExpired) {
		t.Errorf("forged setup: err = %v", err)
	}
	// A stored secret is no setup token, though both are sealed alike.
	if sealed, err := e.svc.sealTwoFactor(setup.Secret); err != nil {
		t.Fatal(err)
	} else if _, err := e.svc.EnableTwoFactor(ctx, e.sess, sealed, e.code()); !errors.Is(err, ErrSetupExpired) {
		t.Errorf("sealed secret as setup: err = %v", err)
	}
	e.clock.Advance(twoFactorSetupTTL + time.Second)
	if _, err := e.svc.EnableTwoFactor(ctx, e.sess, setup.Token, e.code()); !errors.Is(err, ErrSetupExpired) {
		t.Errorf("late: err = %v", err)
	}
	if on, _, _ := e.svc.TwoFactor(ctx, e.sess.UserID); on {
		t.Fatal("a failed setup turned it on")
	}
	if _, ok := e.sessions.All()[stolen.SessionID]; !ok {
		t.Fatal("a failed setup ended other sessions")
	}

	setup = start()
	if _, err := e.svc.EnableTwoFactor(ctx, e.sess, setup.Token, e.code()); err != nil {
		t.Fatal(err)
	}
	got := e.sessions.All()
	if _, ok := got[e.sess.ID]; !ok || len(got) != 1 {
		t.Errorf("sessions = %v, want only the one it was turned on from", got)
	}
	if _, err := e.svc.EnableTwoFactor(ctx, e.sess, setup.Token, e.code()); !errors.Is(err, ErrTwoFactorOn) {
		t.Errorf("twice: err = %v", err)
	}
}

func TestTwoFactorNeedsAPassword(t *testing.T) {
	svc, repo, _, _, _ := newSvc(t, "")
	repo.Users["sso"] = domain.User{ID: "sso", Email: "sso@x.y"}
	if _, err := svc.StartTwoFactor(context.Background(), core.Session{UserID: "sso"}, "any"); !errors.Is(err, ErrTwoFactorNoPassword) {
		t.Errorf("err = %v, want ErrTwoFactorNoPassword", err)
	}
}

// Changing RUNWISP_AUTH_SECRET_KEY makes the app's codes unreadable, never
// optional; recovery codes don't depend on it.
func TestTwoFactorAfterAuthKeyChange(t *testing.T) {
	e := newTFEnv(t)
	e.svc.cfg.SecretKey = "another"
	e.login(tfPass, "", ErrTwoFactorRequired)
	e.login(tfPass, e.nextCode(), ErrTwoFactorUnreadable)
	e.login(tfPass, e.recovery[0], nil)
}

func TestResetTwoFactor(t *testing.T) {
	e := newTFEnv(t)
	ctx := context.Background()
	if err := e.svc.ResetTwoFactor(ctx, "nobody@x.y"); err == nil {
		t.Error("reset for an unknown address succeeded")
	}
	if err := e.svc.ResetTwoFactor(ctx, "A@b.c"); err != nil {
		t.Fatal(err)
	}
	e.login(tfPass, "", nil)
	if err := e.svc.ResetTwoFactor(ctx, tfEmail); !errors.Is(err, ErrTwoFactorOff) {
		t.Errorf("reset while off: err = %v", err)
	}
}

// Single sign-on isn't asked for a code. An account with both keeps its
// two-factor sign-in for when the password works again, unless the provider's
// identity takes over an account whose address was never verified.
func TestTwoFactorAndSingleSignOn(t *testing.T) {
	for _, verifiedEmail := range []bool{true, false} {
		e := newOIDCEnv(t, AccessPolicy{SignupMode: config.SignupDisabled})
		ctx := context.Background()
		hash, err := password.Hash(tfPass)
		if err != nil {
			t.Fatal(err)
		}
		user := domain.User{ID: "u1", Email: "alice@example.com", PasswordHash: &hash}
		if verifiedEmail {
			at := time.Unix(0, 0).UTC()
			user.EmailVerifiedAt = &at
		}
		e.repo.Users[user.ID] = user
		if _, err := e.repo.InsertTwoFactor(ctx, user.ID, domain.TwoFactor{Secret: "s"}, []string{"h"}, e.clock.Now()); err != nil {
			t.Fatal(err)
		}
		if _, err := e.svc.Login(ctx, user.Email, tfPass, "", "", "", ""); !errors.Is(err, ErrTwoFactorRequired) {
			t.Fatalf("password sign-in: err = %v, want ErrTwoFactorRequired", err)
		}

		res, err := e.login(t, verified("sub-1", user.Email), "", testSetup)
		if err != nil || res.SessionID == "" {
			t.Fatalf("single sign-on: %+v, %v", res, err)
		}
		if on, _, _ := e.svc.TwoFactor(ctx, user.ID); on != verifiedEmail {
			t.Errorf("verified=%v: two-factor on after linking = %v", verifiedEmail, on)
		}
		if _, err := e.svc.Login(ctx, user.Email, tfPass, "", "", "", ""); !errors.Is(err, ErrPasswordLoginDisabled) && !errors.Is(err, ErrInvalidCredentials) {
			t.Errorf("verified=%v: password sign-in after linking: err = %v", verifiedEmail, err)
		}
		// Single sign-on is taken out of the config: passwords work again.
		e.svc.oidc = nil
		want := ErrTwoFactorRequired
		if !verifiedEmail {
			want = ErrInvalidCredentials // the takeover dropped the password too
		}
		if _, err := e.svc.Login(ctx, user.Email, tfPass, "", "", "", ""); !errors.Is(err, want) {
			t.Errorf("verified=%v: password sign-in without a provider: err = %v, want %v", verifiedEmail, err, want)
		}
	}
}
