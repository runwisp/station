package orgmgmt

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/auth/password"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
)

type recordedTopics []string

func (p *recordedTopics) Publish(_ context.Context, topic string, _ any) error {
	*p = append(*p, topic)
	return nil
}

// Only an owner deletes an org, confirming their password; the delete marks
// it deleting, revokes its API tokens and announces it.
func TestDeleteOrgOwnerOnly(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	var published recordedTopics
	f.svc.publisher = &published
	alice, _ := f.signupUser("a@x.com", "Alice")
	org, _ := f.svc.CreateOrg(ctx, alice, "Acme")
	uid := "bob"
	if _, err := f.repo.InsertMember(ctx, domain.Member{ID: "bob-member", OrgID: org.ID, UserID: &uid,
		Permissions: []string{"org.manage"}, Status: domain.MemberActive}); err != nil {
		t.Fatal(err)
	}
	f.repo.apiTokens["t1"] = domain.APIToken{ID: "t1", OrgID: org.ID, CreatedBy: alice.UserID}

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
	if len(f.repo.apiTokens) != 0 {
		t.Errorf("API tokens left: %v", f.repo.apiTokens)
	}
	if len(published) != 1 || published[0] != msg.TopicOrgDeleted(org.ID) {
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
	f.repo.mu.Lock()
	defer f.repo.mu.Unlock()
	u := f.repo.users[userID]
	u.PasswordHash = &hash
	f.repo.users[userID] = u
}

