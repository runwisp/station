package authsvc

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/auth/magiclink"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/config"
)

// ------------ tests ------------

func TestSignupCreatesUserAndSession(t *testing.T) {
	svc, repo, _, sessions, _ := newSvc(t, "")

	res, err := svc.Signup(context.Background(), "Alice@Example.com", "hunter2!", "Alice", "1.2.3.4", "ua/1", "", testSetup)
	if err != nil {
		t.Fatalf("signup: %v", err)
	}
	if res.User.Email != "alice@example.com" {
		t.Errorf("email not normalized: %q", res.User.Email)
	}
	if res.SessionID == "" {
		t.Error("expected session id")
	}
	if _, ok := sessions.All()[res.SessionID]; !ok {
		t.Error("session not stored")
	}
	if _, err := repo.GetUserByEmail(context.Background(), "alice@example.com"); err != nil {
		t.Errorf("user not stored: %v", err)
	}
}

func TestSignupNeedingVerificationGatesLogin(t *testing.T) {
	svc, _, sender, _, _ := newSvc(t, "http://dash.local")
	ctx := context.Background()

	res, err := svc.Signup(ctx, "a@b.c", "hunter2!", "A", "", "", "", testSetup)
	if err != nil {
		t.Fatalf("signup: %v", err)
	}
	if res.SessionID != "" || !res.EmailVerificationRequired {
		t.Fatalf("unverified signup got session %q, required=%v", res.SessionID, res.EmailVerificationRequired)
	}
	if sender.verifyCalls != 1 {
		t.Errorf("verify email send count = %d", sender.verifyCalls)
	}
	if _, err := svc.Login(ctx, "a@b.c", "wrong", "", "", "", ""); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong password: err = %v, want ErrInvalidCredentials", err)
	}
	if _, err := svc.Login(ctx, "a@b.c", "hunter2!", "", "", "", ""); !errors.Is(err, ErrEmailNotVerified) {
		t.Fatalf("unverified login: err = %v, want ErrEmailNotVerified", err)
	}
	err = svc.ResendVerification(ctx, "a@b.c")
	svc.mails.Wait()
	if err != nil || sender.verifyCalls != 2 {
		t.Fatalf("resend: err=%v calls=%d", err, sender.verifyCalls)
	}
}

func TestSignupRejectsDuplicateEmail(t *testing.T) {
	svc, _, _, _, _ := newSvc(t, "")
	_, _ = svc.Signup(context.Background(), "a@b.c", "hunter2!", "A", "", "", "", testSetup)

	_, err := svc.Signup(context.Background(), "a@b.c", "hunter2!", "B", "", "", "", testSetup)
	if !errors.Is(err, ErrEmailTaken) {
		t.Errorf("err = %v, want ErrEmailTaken", err)
	}
}

// With email verification on, a taken address must answer like a new one
// (no account enumeration); the owner gets a note instead of a link.
func TestSignupTakenEmailLooksLikeNewWhenEmailEnabled(t *testing.T) {
	ctx := context.Background()
	svc, repo, sender, _, _ := newSvcWithAccess(t, "https://dash.example", AccessPolicy{RequireEmailVerification: true, SMTPEnabled: true})
	if _, err := svc.Signup(ctx, "a@b.c", "hunter2!", "A", "", "", "", testSetup); err != nil {
		t.Fatalf("first signup: %v", err)
	}
	usersBefore := len(repo.Users)

	res, err := svc.Signup(ctx, "A@b.c", "other-pass", "B", "", "", "", testSetup)
	if err != nil {
		t.Fatalf("taken signup: err = %v, want the new-signup shape", err)
	}
	if !res.EmailVerificationRequired || res.SessionID != "" || res.User.Email != "a@b.c" || res.User.Name != "B" || res.User.EmailVerifiedAt != nil {
		t.Errorf("taken signup result = %+v, want an unverified new-looking user", res)
	}
	if sender.existsCalls != 1 || sender.verifyCalls != 1 {
		t.Errorf("exists notes = %d, verify links = %d; want 1, 1", sender.existsCalls, sender.verifyCalls)
	}
	if len(repo.Users) != usersBefore {
		t.Errorf("users = %d, want %d (no new row)", len(repo.Users), usersBefore)
	}
}

// ----- new: access policy + signup-mode coverage -----

func TestSignupWithoutVerificationLeavesAddressUnproven(t *testing.T) {
	access := AccessPolicy{
		RequireEmailVerification: false,
		SignupMode:               config.SignupInviteOnly,
		SMTPEnabled:              false,
	}
	svc, repo, sender, _, _ := newSvcWithAccess(t, "", access)

	// Empty user table → first-user bootstrap allowed with the setup token.
	res, err := svc.Signup(context.Background(), "first@user.com", "hunter2!", "First", "", "", "", armSetup(t, svc))
	if err != nil {
		t.Fatalf("signup: %v", err)
	}
	if res.EmailVerificationRequired {
		t.Error("EmailVerificationRequired = true, want false")
	}
	if sender.verifyCalls != 0 {
		t.Errorf("verify send called %d times, want 0", sender.verifyCalls)
	}
	// Signing in doesn't need it, but nothing proved the address, so it must
	// not read as verified (invites and single sign-on trust that).
	stored := repo.Users[res.User.ID]
	if stored.EmailVerifiedAt != nil {
		t.Error("EmailVerifiedAt set for an address nothing proved")
	}
	if _, err := svc.Login(context.Background(), "first@user.com", "hunter2!", "", "", "", ""); err != nil {
		t.Errorf("login without verification required: %v", err)
	}
}

func TestSignupInviteOnlyRejectsSecondSignupWithoutToken(t *testing.T) {
	access := AccessPolicy{
		RequireEmailVerification: false,
		SignupMode:               config.SignupInviteOnly,
		SMTPEnabled:              false,
	}
	svc, _, _, _, _ := newSvcWithAccess(t, "", access)

	if _, err := svc.Signup(context.Background(), "first@user.com", "hunter2!", "First", "", "", "", armSetup(t, svc)); err != nil {
		t.Fatalf("first signup: %v", err)
	}
	_, err := svc.Signup(context.Background(), "spammer@x.y", "hunter2!", "Spam", "", "", "", "")
	if !errors.Is(err, ErrSignupInviteOnly) {
		t.Errorf("err = %v, want ErrSignupInviteOnly", err)
	}
}

func TestSignupInviteOnlyAcceptsValidInviteToken(t *testing.T) {
	access := AccessPolicy{
		RequireEmailVerification: false,
		SignupMode:               config.SignupInviteOnly,
		SMTPEnabled:              false,
	}
	svc, repo, sender, _, _ := newSvcWithAccess(t, "", access)

	if _, err := svc.Signup(context.Background(), "first@user.com", "hunter2!", "First", "", "", "", armSetup(t, svc)); err != nil {
		t.Fatalf("first signup: %v", err)
	}

	// Plant a pending org invite verification row for invitee@x.y.
	row := domain.Verification{
		ID:         "v1",
		Identifier: "invite:org1:invitee@x.y",
		Value:      magiclink.TokenHash("tok1.payload"),
		ExpiresAt:  time.Now().Add(time.Hour).UTC(),
	}
	repo.Verifications[row.ID] = row
	sender.identifierVerify = func(identifier, fullToken string, expiresAt, now time.Time) error {
		if identifier != row.Identifier || magiclink.TokenHash(fullToken) != row.Value {
			return errors.New("token mismatch")
		}
		return nil
	}

	res, err := svc.Signup(context.Background(), "invitee@x.y", "hunter2!", "Inv", "", "", "tok1.payload", "")
	if err != nil {
		t.Fatalf("invite signup: %v", err)
	}
	if res.User.ID == "" || res.SessionID == "" {
		t.Error("user or session not created")
	}
	// The inviter can copy the invite link and sign up as the invitee, so the
	// invite proves nothing about the address.
	if repo.Users[res.User.ID].EmailVerifiedAt != nil {
		t.Error("invite signup marked the address verified")
	}
	// Verification row must NOT be consumed: the AcceptInvite flow runs
	// after first login and is the single point where the token is deleted.
	if _, ok := repo.Verifications["v1"]; !ok {
		t.Error("invite verification row was consumed during signup")
	}
}

func TestSignupInviteOnlyRejectsTokenForDifferentEmail(t *testing.T) {
	access := AccessPolicy{
		RequireEmailVerification: false,
		SignupMode:               config.SignupInviteOnly,
		SMTPEnabled:              false,
	}
	svc, repo, _, _, _ := newSvcWithAccess(t, "", access)

	if _, err := svc.Signup(context.Background(), "first@user.com", "hunter2!", "First", "", "", "", armSetup(t, svc)); err != nil {
		t.Fatalf("first signup: %v", err)
	}

	repo.Verifications["v1"] = domain.Verification{
		ID:         "v1",
		Identifier: "invite:org1:invitee@x.y",
		Value:      magiclink.TokenHash("tok1.payload"),
		ExpiresAt:  time.Now().Add(time.Hour).UTC(),
	}

	_, err := svc.Signup(context.Background(), "wrong@x.y", "hunter2!", "Wrong", "", "", "tok1.payload", "")
	if !errors.Is(err, ErrSignupInviteOnly) {
		t.Errorf("err = %v, want ErrSignupInviteOnly (email mismatch)", err)
	}
}

func TestSignupDisabledRejectsAll(t *testing.T) {
	access := AccessPolicy{SignupMode: config.SignupDisabled}
	svc, _, _, _, _ := newSvcWithAccess(t, "", access)

	if _, err := svc.Signup(context.Background(), "first@user.com", "hunter2!", "First", "", "", "", armSetup(t, svc)); err != nil {
		t.Fatalf("first signup with setup token: %v", err)
	}
	_, err := svc.Signup(context.Background(), "second@user.com", "hunter2!", "Second", "", "", "", "")
	if !errors.Is(err, ErrSignupDisabled) {
		t.Errorf("err = %v, want ErrSignupDisabled", err)
	}
}

// An unclaimed instance must not hand its owner account to whoever reaches the
// port first: in every signup mode, open included, the first account needs
// the setup token the station logged, and the link is offered only while no
// user exists.
func TestSignupFirstAccountNeedsSetupToken(t *testing.T) {
	for _, mode := range []config.SignupMode{config.SignupOpen, config.SignupInviteOnly, config.SignupDisabled} {
		svc, _, _, _, _ := newSvcWithAccess(t, "", AccessPolicy{SignupMode: mode})
		token := armSetup(t, svc)
		for _, bad := range []string{"", "wrong"} {
			if _, err := svc.Signup(context.Background(), "first@user.com", "hunter2!", "F", "", "", "", bad); !errors.Is(err, ErrSetupRequired) {
				t.Fatalf("%s: token %q: err = %v, want ErrSetupRequired", mode, bad, err)
			}
		}
		if _, err := svc.Signup(context.Background(), "first@user.com", "hunter2!", "F", "", "", "", token); err != nil {
			t.Fatalf("%s: signup with token: %v", mode, err)
		}
		if needs, _ := svc.NeedsSetup(context.Background()); needs {
			t.Errorf("%s: NeedsSetup after first account", mode)
		}
	}
	pinned, _, _, _, _ := newSvcWithAccess(t, "", AccessPolicy{SignupMode: config.SignupOpen})
	if link, _ := pinned.ArmSetup(context.Background(), "http://x", "pinned"); link != "http://x/signup?setup=pinned" {
		t.Errorf("pinned setup link = %q", link)
	}
}

// The last account can be deleted while the station runs: its setup link, and
// nothing less, must then create a first account again.
func TestSetupLinkWorksAfterLastAccountIsDeleted(t *testing.T) {
	ctx := context.Background()
	svc, repo, _, _, _ := newSvcWithAccess(t, "", AccessPolicy{SignupMode: config.SignupInviteOnly})
	repo.Users["u1"] = domain.User{ID: "u1", Email: "old@user.com"}
	if link, err := svc.ArmSetup(ctx, "http://x", "tok"); err != nil || link != "" {
		t.Fatalf("ArmSetup with an account = %q, %v; want no link", link, err)
	}
	if needs, _ := svc.NeedsSetup(ctx); needs {
		t.Fatal("NeedsSetup with an account")
	}
	if err := repo.DeleteUser(ctx, "u1"); err != nil {
		t.Fatal(err)
	}
	if needs, _ := svc.NeedsSetup(ctx); !needs {
		t.Error("NeedsSetup = false without accounts")
	}
	if _, err := svc.Signup(ctx, "first@user.com", "hunter2!", "F", "", "", "", ""); !errors.Is(err, ErrSetupRequired) {
		t.Fatalf("without the token: err = %v, want ErrSetupRequired", err)
	}
	if _, err := svc.Signup(ctx, "first@user.com", "hunter2!", "F", "", "", "", "tok"); err != nil {
		t.Fatalf("with the token: %v", err)
	}
}

// armSetup arms the first-account bootstrap and returns the token from the link.
func armSetup(t *testing.T, svc *Service) string {
	t.Helper()
	link, err := svc.ArmSetup(context.Background(), "http://station.test", "")
	if err != nil || !strings.HasPrefix(link, "http://station.test/signup?setup=") {
		t.Fatalf("ArmSetup = %q, %v", link, err)
	}
	return strings.TrimPrefix(link, "http://station.test/signup?setup=")
}

func TestSignupRequireVerifySurfacesDeliveryFailure(t *testing.T) {
	access := AccessPolicy{
		RequireEmailVerification: true,
		SignupMode:               config.SignupOpen,
		SMTPEnabled:              true,
	}
	svc, repo, sender, _, _ := newSvcWithAccess(t, "http://dash.local", access)
	sender.verifySendErr = magiclink.ErrEmailDisabled

	_, err := svc.Signup(context.Background(), "x@y.z", "hunter2!", "X", "", "", "", testSetup)
	if !errors.Is(err, ErrEmailDeliveryFailed) {
		t.Errorf("err = %v, want ErrEmailDeliveryFailed", err)
	}
	// User is inserted before the email send attempt; assert documented state.
	if _, err := repo.GetUserByEmail(context.Background(), "x@y.z"); err != nil {
		t.Error("user row missing, current contract is to leave the row in place")
	}
}

// Retrying the setup link once the first account exists (its verification
// email failed, say) points to signing in, not to a closed signup.
func TestSignupSetupLinkAfterFirstAccount(t *testing.T) {
	svc, _, _, _, _ := newSvcWithAccess(t, "", AccessPolicy{SignupMode: config.SignupInviteOnly})
	token := armSetup(t, svc)
	if _, err := svc.Signup(context.Background(), "first@user.com", "hunter2!", "First", "", "", "", token); err != nil {
		t.Fatalf("first signup: %v", err)
	}
	if _, err := svc.Signup(context.Background(), "first@user.com", "hunter2!", "First", "", "", "", token); !errors.Is(err, ErrSetupDone) {
		t.Fatalf("retry err = %v, want ErrSetupDone", err)
	}
}
