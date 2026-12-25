package authsvc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/auth/magiclink"
	"github.com/runwisp/station-backend/internal/auth/password"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

// An account without a password changes its email on a recent sign-in instead.
func TestUpdateProfileEmailWithoutPassword(t *testing.T) {
	svc, repo, _, _, clock := newSvc(t, "http://dash.local")
	ctx := context.Background()
	repo.Users["u-sso"] = domain.User{ID: "u-sso", Email: "sso@example.com", Name: "S"}
	now := clock.Now()

	old := core.Session{UserID: "u-sso", CreatedAt: now.Add(-11 * time.Minute)}
	if _, err := svc.UpdateProfile(ctx, old, "S", "new@example.com", false, ""); !errors.Is(err, ErrSignInTooOld) {
		t.Fatalf("old sign-in: err = %v, want ErrSignInTooOld", err)
	}
	recent := core.Session{UserID: "u-sso", CreatedAt: now.Add(-time.Minute)}
	got, err := svc.UpdateProfile(ctx, recent, "S", "new@example.com", false, "")
	if err != nil || got.Email != "new@example.com" {
		t.Fatalf("recent sign-in: email = %q, err = %v", got.Email, err)
	}
}

// A changed address is unproven even where sign-in doesn't require
// verification: invites and single sign-on trust a verified address.
func TestUpdateProfileEmailClearsVerification(t *testing.T) {
	svc, repo, sender, _, _ := newSvcWithAccess(t, "", AccessPolicy{RequireEmailVerification: false})
	ctx := context.Background()
	hash, err := password.Hash("hunter2!")
	if err != nil {
		t.Fatal(err)
	}
	verifiedAt := time.Unix(0, 0).UTC()
	repo.Users["u1"] = domain.User{ID: "u1", Email: "me@example.com", Name: "M", PasswordHash: &hash, EmailVerifiedAt: &verifiedAt}

	got, err := svc.UpdateProfile(ctx, core.Session{UserID: "u1"}, "M", "boss@example.com", false, "hunter2!")
	if err != nil {
		t.Fatal(err)
	}
	if got.EmailVerifiedAt != nil || repo.Users["u1"].EmailVerifiedAt != nil {
		t.Error("changed email still reads as verified")
	}
	// The previous address hears about it: resets now go to the new one.
	if len(sender.changedFrom) != 1 || sender.changedFrom[0] != "me@example.com" {
		t.Errorf("change notice went to %v, want [me@example.com]", sender.changedFrom)
	}
}

// With verification required, an email change waits for the new address's
// link: a typo must not lock the account out of the address that works.
func TestUpdateProfileEmailPending(t *testing.T) {
	ctx := context.Background()
	const oldMail, newMail = "me@example.com", "new@example.com"
	setup := func(t *testing.T) (*Service, *fakeRepo, *fakeSender, *timex.FakeClock, func(email string)) {
		svc, repo, sender, _, _ := newSvcWithAccess(t, "http://dash.local", AccessPolicy{RequireEmailVerification: true, SMTPEnabled: true})
		sender.verifyOK = true
		clock := timex.NewFakeAt(time.Now())
		svc.clock = clock
		hash, err := password.Hash("hunter2!")
		if err != nil {
			t.Fatal(err)
		}
		at := clock.Now()
		avatar := gravatarURL(oldMail)
		repo.Users["u1"] = domain.User{ID: "u1", Email: oldMail, Name: "M", Image: &avatar, PasswordHash: &hash, EmailVerifiedAt: &at}
		return svc, repo, sender, clock, func(email string) {
			t.Helper()
			if _, err := svc.UpdateProfile(ctx, core.Session{UserID: "u1"}, "M", email, true, "hunter2!"); err != nil {
				t.Fatal(err)
			}
			repo.verifyLink("u1", email, "link:"+email)
		}
	}
	login := func(svc *Service, email string) error {
		_, err := svc.Login(ctx, email, "hunter2!", "", "", "", "")
		return err
	}

	t.Run("applies once verified", func(t *testing.T) {
		svc, repo, sender, _, change := setup(t)
		change(newMail)
		if len(sender.changedFrom) != 1 || sender.changedFrom[0] != oldMail {
			t.Errorf("notice went to %v, want the address in force", sender.changedFrom)
		}
		if err := login(svc, oldMail); err != nil {
			t.Fatalf("sign-in with the old address: %v", err)
		}
		if err := login(svc, newMail); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("sign-in with the unproven address: err = %v", err)
		}
		if err := svc.VerifyEmail(ctx, newMail, "link:"+newMail); err != nil {
			t.Fatal(err)
		}
		if u := repo.Users["u1"]; u.Email != newMail || u.PendingEmail != "" || u.EmailVerifiedAt == nil || *u.Image != gravatarURL(newMail) {
			t.Errorf("after the link: %+v", u)
		}
	})
	t.Run("a dead link changes nothing", func(t *testing.T) {
		for name, after := range map[string]func(*Service, *fakeRepo, func(string)) error{
			"cancelled": func(_ *Service, _ *fakeRepo, change func(string)) error { change(oldMail); return ErrInvalidToken },
			"corrected": func(_ *Service, _ *fakeRepo, change func(string)) error {
				change("right@example.com")
				return ErrInvalidToken
			},
			"new password": func(svc *Service, _ *fakeRepo, _ func(string)) error {
				if err := svc.ResetPassword(ctx, oldMail, "t", "newpw!!!"); err != nil {
					t.Fatal(err)
				}
				return ErrInvalidToken
			},
			"address taken": func(_ *Service, repo *fakeRepo, _ func(string)) error {
				repo.Users["u2"] = domain.User{ID: "u2", Email: newMail}
				return ErrEmailTaken
			},
		} {
			svc, repo, _, _, change := setup(t)
			change(newMail)
			want := after(svc, repo, change)
			if err := svc.VerifyEmail(ctx, newMail, "link:"+newMail); !errors.Is(err, want) {
				t.Errorf("%s: err = %v, want %v", name, err, want)
			}
			if got := repo.Users["u1"].Email; got != oldMail {
				t.Errorf("%s: email = %q", name, got)
			}
		}
	})
	t.Run("expires with its link", func(t *testing.T) {
		svc, _, _, clock, change := setup(t)
		change(newMail)
		clock.Advance(magiclink.EmailVerificationTTL)
		if me, err := svc.Me(ctx, core.Session{UserID: "u1"}); err != nil || me.User.PendingEmail != "" {
			t.Errorf("pending = %q, %v; want none", me.User.PendingEmail, err)
		}
	})
	t.Run("undeliverable saves nothing", func(t *testing.T) {
		svc, repo, sender, _, _ := setup(t)
		sender.verifySendErr = errors.New("relay down")
		if _, err := svc.UpdateProfile(ctx, core.Session{UserID: "u1"}, "Other", newMail, true, "hunter2!"); !errors.Is(err, ErrEmailDeliveryFailed) {
			t.Fatalf("err = %v, want ErrEmailDeliveryFailed", err)
		}
		if u := repo.Users["u1"]; u.PendingEmail != "" || u.Name != "M" {
			t.Errorf("saved %+v", u)
		}
	})
}
