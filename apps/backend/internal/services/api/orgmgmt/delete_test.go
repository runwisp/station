package orgmgmt

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/auth/password"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/testutil/pubrec"
)

// Only an owner deletes an org, confirming their password; the delete marks
// it deleting, revokes its API tokens and announces it.
func TestDeleteOrgOwnerOnly(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	var pub pubrec.Publisher
	f.svc.publisher = &pub
	alice, _ := f.signupUser("a@x.com", "Alice")
	org, _ := f.svc.CreateOrg(ctx, alice, "Acme")
	uid := "bob"
	if _, err := f.repo.InsertMember(ctx, domain.Member{ID: "bob-member", OrgID: org.ID, UserID: &uid,
		Permissions: []string{"org.manage"}, Status: domain.MemberActive}); err != nil {
		t.Fatal(err)
	}
	f.repo.APITokens["t1"] = domain.APIToken{ID: "t1", OrgID: org.ID, CreatedBy: alice.UserID}

	bob := f.fresh(alice)
	bob.ID, bob.UserID = "bob.s", uid
	if err := f.svc.DeleteOrg(ctx, bob, org.ID, ""); !errors.Is(err, ErrNotOwner) {
		t.Fatalf("non-owner delete: err = %v, want ErrNotOwner", err)
	}
	f.withPassword(t, alice.UserID, "secret-pw")
	if err := f.svc.DeleteOrg(ctx, f.fresh(alice), org.ID, "wrong"); !errors.Is(err, ErrWrongPassword) {
		t.Fatalf("wrong password: err = %v, want ErrWrongPassword", err)
	}
	if o, _ := f.repo.GetOrganizationByID(ctx, org.ID); o.Status == domain.OrgDeleting {
		t.Fatal("org deleted with a wrong password")
	}
	if err := f.svc.DeleteOrg(ctx, f.fresh(alice), org.ID, "secret-pw"); err != nil {
		t.Fatalf("DeleteOrg: %v", err)
	}
	if o, _ := f.repo.GetOrganizationByID(ctx, org.ID); o.Status != domain.OrgDeleting {
		t.Errorf("status = %q, want deleting", o.Status)
	}
	if len(f.repo.APITokens) != 0 {
		t.Errorf("API tokens left: %v", f.repo.APITokens)
	}
	if published := pubrec.Topics[any](&pub); len(published) != 1 || published[0] != msg.TopicOrgDeleted(org.ID) {
		t.Errorf("published %v, want the org deleted event", published)
	}
}

// withPassword gives the fixture user a password.
func (f *fixture) withPassword(t *testing.T, userID, pw string) {
	t.Helper()
	hash, err := password.Hash(pw)
	if err != nil {
		t.Fatal(err)
	}
	f.repo.Lock()
	defer f.repo.Unlock()
	u := f.repo.Users[userID]
	u.PasswordHash = &hash
	f.repo.Users[userID] = u
}

// Deleting an account is refused, naming the org, while the user is the last
// owner of an org with other members.
func TestDeleteAccountRefusedForLastOwner(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	alice, _ := f.signupUser("a@x.com", "Alice")
	f.withPassword(t, alice.UserID, "secret-pw")
	org, _ := f.svc.CreateOrg(ctx, alice, "Acme")
	uid := "bob"
	if _, err := f.repo.InsertMember(ctx, domain.Member{ID: "bob-member", OrgID: org.ID, UserID: &uid,
		Permissions: []string{"tasks.read"}, Status: domain.MemberActive}); err != nil {
		t.Fatal(err)
	}

	if bs, _, err := f.svc.AccountDeleteImpact(ctx, alice.UserID); err != nil || len(bs) != 1 || bs[0].OrgName != "Acme" {
		t.Fatalf("blockers = %v, %v; want Acme", bs, err)
	}
	if err := f.svc.DeleteAccount(ctx, f.fresh(alice), "wrong"); !errors.Is(err, ErrWrongPassword) {
		t.Fatalf("wrong password: err = %v", err)
	}
	err := f.svc.DeleteAccount(ctx, f.fresh(alice), "secret-pw")
	var lo *LastOwnerError
	if !errors.As(err, &lo) || lo.OrgName != "Acme" || !errors.Is(err, ErrLastOwner) {
		t.Fatalf("last owner: err = %v, want a LastOwnerError for Acme", err)
	}
	if _, err := f.repo.GetUserByID(ctx, alice.UserID); err != nil {
		t.Errorf("user gone after a refused delete: %v", err)
	}
}

// Otherwise the account goes, with its memberships, API tokens and sessions;
// an org where it was the only member is deleted, one with an owner left is
// kept.
func TestDeleteAccount(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	var pub pubrec.Publisher
	f.svc.publisher = &pub
	alice, _ := f.signupUser("a@x.com", "Alice")
	f.withPassword(t, alice.UserID, "secret-pw")
	solo, _ := f.svc.CreateOrg(ctx, alice, "Solo")
	shared, _ := f.svc.CreateOrg(ctx, f.fresh(alice), "Shared")
	f.addOwner(t, shared.ID, "bob")
	f.repo.APITokens["t1"] = domain.APIToken{ID: "t1", OrgID: shared.ID, CreatedBy: alice.UserID}

	if bs, gone, err := f.svc.AccountDeleteImpact(ctx, alice.UserID); err != nil || len(bs) != 0 || len(gone) != 1 || gone[0].Name != "Solo" {
		t.Fatalf("blockers = %v, deleted = %v, %v; want none, Solo", bs, gone, err)
	}
	if err := f.svc.DeleteAccount(ctx, f.fresh(alice), "secret-pw"); err != nil {
		t.Fatalf("DeleteAccount: %v", err)
	}
	if _, err := f.repo.GetUserByID(ctx, alice.UserID); err == nil {
		t.Error("user still there")
	}
	if ms, _ := f.repo.ListMembersByUser(ctx, alice.UserID); len(ms) != 0 {
		t.Errorf("memberships left: %+v", ms)
	}
	if len(f.repo.APITokens) != 0 {
		t.Errorf("API tokens left: %v", f.repo.APITokens)
	}
	if o, _ := f.repo.GetOrganizationByID(ctx, solo.ID); o.Status != domain.OrgDeleting {
		t.Errorf("solo org status = %q, want deleting", o.Status)
	}
	if o, _ := f.repo.GetOrganizationByID(ctx, shared.ID); o.Status != domain.OrgActive {
		t.Errorf("shared org status = %q, want active", o.Status)
	}
	if published := pubrec.Topics[any](&pub); len(published) != 1 || published[0] != msg.TopicOrgDeleted(solo.ID) {
		t.Errorf("published %v, want only the solo org deleted", published)
	}
}

// A user without a password (single sign-on) deletes their account with a
// session that signed in within RecentSignIn, not an older one.
func TestDeleteAccountWithoutPassword(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	alice, _ := f.signupUser("a@x.com", "Alice")
	stale := f.fresh(alice)
	stale.CreatedAt = time.Now().Add(-RecentSignIn - time.Minute)
	if err := f.svc.DeleteAccount(ctx, stale, ""); !errors.Is(err, ErrSignInTooOld) {
		t.Fatalf("old sign-in: err = %v, want ErrSignInTooOld", err)
	}
	recent := f.fresh(alice)
	recent.CreatedAt = time.Now().Add(-time.Minute)
	if err := f.svc.DeleteAccount(ctx, recent, ""); err != nil {
		t.Fatalf("recent sign-in: %v", err)
	}
	if _, err := f.repo.GetUserByID(ctx, alice.UserID); err == nil {
		t.Error("user still there")
	}
}

// Nobody else could open the Station page after its operator, so they stay
// while other accounts exist.
func TestDeleteAccountRefusedForOperator(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	alice, _ := f.signupUser("a@x.com", "Alice")
	bob, _ := f.signupUser("b@x.com", "Bob")
	f.repo.Operator = alice.UserID

	if needed, err := f.svc.OperatorNeeded(ctx, alice.UserID); err != nil || !needed {
		t.Fatalf("OperatorNeeded = %v, %v", needed, err)
	}
	if err := f.svc.DeleteAccount(ctx, f.fresh(alice), ""); !errors.Is(err, ErrOperator) {
		t.Fatalf("operator with others: err = %v, want ErrOperator", err)
	}
	if err := f.svc.DeleteAccount(ctx, f.fresh(bob), ""); err != nil {
		t.Fatalf("someone else: %v", err)
	}
	if err := f.svc.DeleteAccount(ctx, f.fresh(alice), ""); err != nil {
		t.Fatalf("operator alone: %v", err)
	}
}
