package authsvc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/auth/password"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
)

// An account without a password changes its email on a recent sign-in instead.
func TestUpdateProfileEmailWithoutPassword(t *testing.T) {
	svc, repo, _, _, clock := newSvc(t, "http://dash.local")
	ctx := context.Background()
	repo.users["u-sso"] = domain.User{ID: "u-sso", Email: "sso@example.com", Name: "S"}
	repo.usersByEmail["sso@example.com"] = "u-sso"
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
	repo.users["u1"] = domain.User{ID: "u1", Email: "me@example.com", Name: "M", PasswordHash: &hash, EmailVerifiedAt: &verifiedAt}
	repo.usersByEmail["me@example.com"] = "u1"

	got, err := svc.UpdateProfile(ctx, core.Session{UserID: "u1"}, "M", "boss@example.com", false, "hunter2!")
	if err != nil {
		t.Fatal(err)
	}
	if got.EmailVerifiedAt != nil || repo.users["u1"].EmailVerifiedAt != nil {
		t.Error("changed email still reads as verified")
	}
	// The previous address hears about it: resets now go to the new one.
	if len(sender.changedFrom) != 1 || sender.changedFrom[0] != "me@example.com" {
		t.Errorf("change notice went to %v, want [me@example.com]", sender.changedFrom)
	}
}
