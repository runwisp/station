package authsvc

import (
	"context"
	"errors"
	"testing"

	"github.com/runwisp/station-backend/internal/auth/password"
	"github.com/runwisp/station-backend/internal/platform/config"
	"github.com/runwisp/station-backend/internal/platform/memstate"
)

func TestForgotPasswordIsAlwaysOK(t *testing.T) {
	svc, _, sender, _, _ := newSvc(t, "http://dash.local")

	if err := svc.ForgotPassword(context.Background(), "ghost@nowhere.io"); err != nil {
		t.Errorf("unknown user err = %v", err)
	}
	if sender.resetCalls != 0 {
		t.Errorf("reset sent for unknown user, calls = %d", sender.resetCalls)
	}

	_, _ = svc.Signup(context.Background(), "real@user.com", "hunter2!", "Real", "", "", "", testSetup)
	if err := svc.ForgotPassword(context.Background(), "real@user.com"); err != nil {
		t.Errorf("known user err = %v", err)
	}
	svc.mails.Wait()
	if sender.resetCalls != 1 {
		t.Errorf("reset calls = %d, want 1", sender.resetCalls)
	}
}

// The reset email goes out after ForgotPassword answers: a slow SMTP server
// doesn't make a registered address answer slower than an unknown one.
func TestForgotPasswordDoesNotWaitForTheEmail(t *testing.T) {
	svc, _, sender, _, _ := newSvc(t, "http://dash.local")
	_, _ = svc.Signup(context.Background(), "real@user.com", "hunter2!", "Real", "", "", "", testSetup)
	sender.resetHold = make(chan struct{})
	if err := svc.ForgotPassword(context.Background(), "real@user.com"); err != nil {
		t.Fatalf("forgot: %v", err)
	}
	close(sender.resetHold)
	svc.mails.Wait()
	if sender.resetCalls != 1 {
		t.Fatalf("reset calls = %d, want 1", sender.resetCalls)
	}
}

// Anyone can ask for a reset email: from many IPs the per-IP limits don't
// stop them flooding one inbox, so each address gets maxMails an hour.
func TestForgotPasswordCappedPerAddress(t *testing.T) {
	svc, _, sender, _, _ := newSvc(t, "http://dash.local")
	svc.SetPasswordLimiter(memstate.NewRateLimiter(nil))
	ctx := context.Background()
	for _, email := range []string{"a@user.com", "b@user.com"} {
		if _, err := svc.Signup(ctx, email, "hunter2!", "U", "", "", "", testSetup); err != nil {
			t.Fatal(err)
		}
	}
	for range maxMails + 2 {
		if err := svc.ForgotPassword(ctx, "a@user.com"); err != nil {
			t.Fatal(err)
		}
	}
	svc.mails.Wait()
	if sender.resetCalls != maxMails {
		t.Fatalf("reset calls = %d, want %d", sender.resetCalls, maxMails)
	}
	if err := svc.ForgotPassword(ctx, "b@user.com"); err != nil {
		t.Fatal(err)
	}
	svc.mails.Wait()
	if sender.resetCalls != maxMails+1 {
		t.Fatalf("another address's reset was refused: calls = %d", sender.resetCalls)
	}
}

func TestResetPasswordRevokesSessions(t *testing.T) {
	svc, repo, sender, sessions, _ := newSvc(t, "")
	signup, _ := svc.Signup(context.Background(), "a@b.c", "hunter2!", "A", "", "", "", testSetup)
	if len(sessions.All()) != 1 {
		t.Fatalf("expected 1 session pre-reset, got %d", len(sessions.All()))
	}

	sender.verifyOK = true
	if err := svc.ResetPassword(context.Background(), "a@b.c", "any-token", "newpw!!"); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if len(sessions.All()) != 0 {
		t.Errorf("sessions remain: %v", sessions.All())
	}
	if len(repo.apiTokensRevoked) != 1 || repo.apiTokensRevoked[0] != signup.User.ID {
		t.Errorf("API tokens not revoked on reset: %v", repo.apiTokensRevoked)
	}
	user, _ := repo.GetUserByEmail(context.Background(), "a@b.c")
	if user.PasswordHash == nil {
		t.Fatal("password hash cleared")
	}
	if err := password.Check(*user.PasswordHash, "newpw!!"); err != nil {
		t.Errorf("new password mismatch: %v", err)
	}
}

func TestChangePasswordKeepsOnlyCallerSession(t *testing.T) {
	svc, repo, _, sessions, _ := newSvc(t, "")
	ctx := context.Background()
	signup, _ := svc.Signup(ctx, "a@b.c", "hunter2!", "A", "", "", "", testSetup)
	_, _ = svc.Login(ctx, "a@b.c", "hunter2!", "", "", "", "") // a second browser
	sess := sessions.All()[signup.SessionID]

	if _, err := svc.ChangePassword(ctx, sess, "wrong", "newpw!!!"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong current: err = %v", err)
	}
	sid, err := svc.ChangePassword(ctx, sess, "hunter2!", "newpw!!!")
	if err != nil {
		t.Fatalf("change: %v", err)
	}
	got := sessions.All()
	if _, ok := got[sid]; len(got) != 1 || !ok {
		t.Errorf("sessions = %v, want only %q", got, sid)
	}
	user, _ := repo.GetUserByEmail(ctx, "a@b.c")
	if err := password.Check(*user.PasswordHash, "newpw!!!"); err != nil {
		t.Errorf("new password mismatch: %v", err)
	}
}

func TestResetPasswordInvalidToken(t *testing.T) {
	svc, _, sender, _, _ := newSvc(t, "")
	_, _ = svc.Signup(context.Background(), "a@b.c", "hunter2!", "A", "", "", "", testSetup)

	sender.verifyOK = false
	if err := svc.ResetPassword(context.Background(), "a@b.c", "bad", "newpw!!"); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("err = %v, want ErrInvalidToken", err)
	}
}

func TestVerifyEmailStampsUser(t *testing.T) {
	svc, repo, sender, _, _ := newSvc(t, "")
	signup, _ := svc.Signup(context.Background(), "a@b.c", "hunter2!", "A", "", "", "", testSetup)

	sender.verifyOK = true
	repo.verifyLink(signup.User.ID, "a@b.c", "any")
	if err := svc.VerifyEmail(context.Background(), "a@b.c", "any"); err != nil {
		t.Fatalf("verify: %v", err)
	}
	u := repo.Users[signup.User.ID]
	if u.EmailVerifiedAt == nil {
		t.Fatal("EmailVerifiedAt nil")
	}
}

func TestVerifyEmailInvalidToken(t *testing.T) {
	svc, repo, sender, _, _ := newSvc(t, "")
	signup, _ := svc.Signup(context.Background(), "a@b.c", "hunter2!", "A", "", "", "", testSetup)

	sender.verifyOK = false
	repo.verifyLink(signup.User.ID, "a@b.c", "bad")
	if err := svc.VerifyEmail(context.Background(), "a@b.c", "bad"); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("err = %v, want ErrInvalidToken", err)
	}
}

func TestForgotPasswordSilentWhenSMTPDisabled(t *testing.T) {
	access := AccessPolicy{SignupMode: config.SignupOpen, SMTPEnabled: false}
	svc, _, sender, _, _ := newSvcWithAccess(t, "http://dash.local", access)
	if _, err := svc.Signup(context.Background(), "real@x.y", "hunter2!", "R", "", "", "", testSetup); err != nil {
		t.Fatalf("signup: %v", err)
	}
	if err := svc.ForgotPassword(context.Background(), "real@x.y"); err != nil {
		t.Errorf("forgot: %v", err)
	}
	svc.mails.Wait()
	if sender.resetCalls != 0 {
		t.Errorf("reset called %d times despite SMTP disabled", sender.resetCalls)
	}
}
