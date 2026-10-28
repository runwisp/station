package orgmgmt

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

// A user owns at most orgsPerUser orgs; the cap is per user.
func TestCreateOrgCappedPerUser(t *testing.T) {
	f := newFixture(t)
	f.svc.SetOrgsPerUser(1)
	ctx := context.Background()
	alice, _ := f.signupUser("a@x.com", "Alice")
	if _, err := f.svc.CreateOrg(ctx, alice, "Acme"); err != nil {
		t.Fatalf("first org: %v", err)
	}
	if _, err := f.svc.CreateOrg(ctx, alice, "Second"); !errors.Is(err, ErrOrgLimit) {
		t.Fatalf("second org: err = %v, want ErrOrgLimit", err)
	}
	bob, _ := f.signupUser("b@x.com", "Bob")
	if _, err := f.svc.CreateOrg(ctx, bob, "Bobs"); err != nil {
		t.Fatalf("another user's org: %v", err)
	}
}

// An org holds at most maxOrgRoles roles and maxOrgAPITokens unexpired API
// tokens; expired tokens don't count.
func TestRoleAndAPITokenCounts(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	owner, _ := f.signupUser("a@x.com", "Alice")
	org, err := f.svc.CreateOrg(ctx, owner, "Acme")
	if err != nil {
		t.Fatal(err)
	}
	owner = f.fresh(owner)
	for i := len(f.repo.roles); i < maxOrgRoles; i++ {
		if _, err := f.svc.CreateRole(ctx, owner, org.ID, fmt.Sprint("role", i), "", []string{"tasks.read"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.svc.CreateRole(ctx, owner, org.ID, "one-more", "", []string{"tasks.read"}); !errors.Is(err, ErrRoleLimit) {
		t.Fatalf("role past the cap: err = %v, want ErrRoleLimit", err)
	}

	for range maxOrgAPITokens - 1 {
		if _, _, err := f.svc.CreateAPIToken(ctx, owner, org.ID, "t", []string{"tasks.read"}, 0); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := f.svc.CreateAPIToken(ctx, owner, org.ID, "short", []string{"tasks.read"}, 1); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.svc.CreateAPIToken(ctx, owner, org.ID, "t", []string{"tasks.read"}, 0); !errors.Is(err, ErrAPITokenLimit) {
		t.Fatalf("token past the cap: err = %v, want ErrAPITokenLimit", err)
	}
	f.svc.clock = timex.NewFakeAt(time.Now().Add(48 * time.Hour))
	if _, _, err := f.svc.CreateAPIToken(ctx, owner, org.ID, "t", []string{"tasks.read"}, 0); err != nil {
		t.Fatalf("token after one expired: %v", err)
	}
	if n, _ := f.repo.CountAPITokens(ctx, org.ID, 2*maxOrgAPITokens); n != maxOrgAPITokens {
		t.Errorf("tokens after the expired one went = %d, want %d", n, maxOrgAPITokens)
	}
}

// An org holds at most maxOrgMembers members, pending invites included;
// re-inviting a pending address still works at the cap.
func TestMemberCap(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	owner, _ := f.signupUser("a@x.com", "Alice")
	org, err := f.svc.CreateOrg(ctx, owner, "Acme")
	if err != nil {
		t.Fatal(err)
	}
	owner = f.fresh(owner)
	if _, err := f.svc.InviteMember(ctx, owner, org.ID, "pending@x.com", "", time.UTC, nil, nil); err != nil {
		t.Fatal(err)
	}
	f.repo.mu.Lock()
	for i := len(f.repo.members); i < maxOrgMembers; i++ {
		id := fmt.Sprint("filler", i)
		f.repo.members[id] = domain.Member{ID: id, OrgID: org.ID, Status: domain.MemberActive}
	}
	f.repo.mu.Unlock()
	if _, err := f.svc.InviteMember(ctx, owner, org.ID, "new@x.com", "", time.UTC, nil, nil); !errors.Is(err, ErrMemberLimit) {
		t.Fatalf("invite past the cap: err = %v, want ErrMemberLimit", err)
	}
	if _, err := f.svc.InviteMember(ctx, owner, org.ID, "pending@x.com", "", time.UTC, nil, nil); err != nil {
		t.Fatalf("re-invite at the cap: %v", err)
	}
}
