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
	if _, ok := sessions.byID[res.SessionID]; !ok {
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
	if _, err := svc.Login(ctx, "a@b.c", "wrong", "", ""); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong password: err = %v, want ErrInvalidCredentials", err)
	}
	if _, err := svc.Login(ctx, "a@b.c", "hunter2!", "", ""); !errors.Is(err, ErrEmailNotVerified) {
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
	usersBefore := len(repo.users)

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
	if len(repo.users) != usersBefore {
		t.Errorf("users = %d, want %d (no new row)", len(repo.users), usersBefore)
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
	stored := repo.users[res.User.ID]
	if stored.EmailVerifiedAt != nil {
		t.Error("EmailVerifiedAt set for an address nothing proved")
	}
	if _, err := svc.Login(context.Background(), "first@user.com", "hunter2!", "", ""); err != nil {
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

