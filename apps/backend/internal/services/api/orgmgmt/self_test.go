package orgmgmt

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/memstate"
)

func TestMyInvitesAcceptDeclineAndLeave(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	owner, _ := f.signupUser("a@x.com", "Alice")
	acme, err := f.svc.CreateOrg(ctx, owner, "Acme")
	if err != nil {
		t.Fatal(err)
	}
	beta, err := f.svc.CreateOrg(ctx, f.fresh(owner), "Beta")
	if err != nil {
		t.Fatal(err)
	}
	for _, org := range []string{acme.ID, beta.ID} {
		if _, err := f.svc.InviteMember(ctx, f.fresh(owner), org, "bob@x.com", "", time.UTC, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	bob, _ := f.signupUser("bob@x.com", "Bob")
	carol, _ := f.signupUser("carol@x.com", "Carol")

	invites, _, _, err := f.svc.ListMyInvites(ctx, bob, "", 50)
	if err != nil || len(invites) != 2 {
		t.Fatalf("ListMyInvites = %+v, %v; want 2", invites, err)
	}
	if mine, _, _, _ := f.svc.ListMyInvites(ctx, carol, "", 50); len(mine) != 0 {
		t.Fatalf("carol sees bob's invites: %+v", mine)
	}
	byOrg := map[string]string{}
	for _, i := range invites {
		byOrg[i.OrgID] = i.ID
	}

	if _, err := f.svc.AcceptMyInvite(ctx, carol, byOrg[acme.ID]); !errors.Is(err, ErrInvalidInviteToken) {
		t.Fatalf("carol accepting bob's invite: err = %v", err)
	}
	if joined, err := f.svc.AcceptMyInvite(ctx, bob, byOrg[acme.ID]); err != nil || joined.ID != acme.ID {
		t.Fatalf("AcceptMyInvite = %+v, %v", joined, err)
	}
	audit := &auditSink{}
	f.svc.SetAudit(audit)
	if err := f.svc.DeclineMyInvite(ctx, bob, byOrg[beta.ID]); err != nil {
		t.Fatalf("DeclineMyInvite: %v", err)
	}
	if len(audit.entries) != 1 || audit.orgs[0] != beta.ID || audit.entries[0].Action != "member.decline" {
		t.Fatalf("decline audit = %+v in %v, want member.decline in %s", audit.entries, audit.orgs, beta.ID)
	}
	f.svc.SetAudit(nil)
	if left, _, _, _ := f.svc.ListMyInvites(ctx, bob, "", 50); len(left) != 0 {
		t.Fatalf("invites after accept+decline: %+v", left)
	}

	if err := f.svc.LeaveOrg(ctx, bob, acme.ID); err != nil {
		t.Fatalf("LeaveOrg: %v", err)
	}
	if _, err := f.repo.GetMemberByOrgUser(ctx, acme.ID, bob.UserID); err == nil {
		t.Fatal("bob still a member after leaving")
	}
}

// The last owner can't leave; once someone else is an owner, the org's
// creator can.
func TestLeaveKeepsAnOwner(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	alice, _ := f.signupUser("a@x.com", "Alice")
	org, _ := f.svc.CreateOrg(ctx, alice, "Acme")

	if err := f.svc.LeaveOrg(ctx, f.fresh(alice), org.ID); !errors.Is(err, ErrLastOwner) {
		t.Fatalf("last owner leaving: err = %v, want ErrLastOwner", err)
	}
	f.addOwner(t, org.ID, "bob")
	if err := f.svc.LeaveOrg(ctx, f.fresh(alice), org.ID); err != nil {
		t.Fatalf("creator leaving with another owner: %v", err)
	}
}

// An address nobody proved (set on a profile, or signed up with while the
// station doesn't verify) must not collect the invites sent to it.
func TestMyInvitesIgnoreUnprovenEmail(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	owner, _ := f.signupUser("a@x.com", "Alice")
	acme, err := f.svc.CreateOrg(ctx, owner, "Acme")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.InviteMember(ctx, f.fresh(owner), acme.ID, "newhire@x.com", "", time.UTC, nil, nil); err != nil {
		t.Fatal(err)
	}
	mallory, user := f.signupUser("newhire@x.com", "Mallory")
	user.EmailVerifiedAt = nil
	f.repo.users[user.ID] = user

	if mine, _, _, err := f.svc.ListMyInvites(ctx, mallory, "", 50); err != nil || len(mine) != 0 {
		t.Fatalf("ListMyInvites = %+v, %v; want none", mine, err)
	}
	var inviteID string
	for _, m := range f.repo.members {
		if m.InvitedEmail != nil && *m.InvitedEmail == "newhire@x.com" {
			inviteID = m.ID
		}
	}
	if _, err := f.svc.AcceptMyInvite(ctx, mallory, inviteID); !errors.Is(err, ErrInvalidInviteToken) {
		t.Fatalf("AcceptMyInvite err = %v, want ErrInvalidInviteToken", err)
	}
}

// Every invite mails an address the org admin picks through the operator's
// relay: past maxInvites an hour, the org's invites are refused.
func TestInvitesCappedPerOrg(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.svc.SetPasswordLimiter(memstate.NewRateLimiter(nil))
	owner, _ := f.signupUser("a@x.com", "Alice")
	acme, err := f.svc.CreateOrg(ctx, owner, "Acme")
	if err != nil {
		t.Fatal(err)
	}
	beta, err := f.svc.CreateOrg(ctx, f.fresh(owner), "Beta")
	if err != nil {
		t.Fatal(err)
	}
	for i := range maxInvites {
		if _, err := f.svc.InviteMember(ctx, f.fresh(owner), acme.ID, fmt.Sprintf("u%d@x.com", i), "", time.UTC, nil, nil); err != nil {
			t.Fatalf("invite %d: %v", i+1, err)
		}
	}
	if _, err := f.svc.InviteMember(ctx, f.fresh(owner), acme.ID, "late@x.com", "", time.UTC, nil, nil); !errors.Is(err, ErrInviteLimited) {
		t.Fatalf("invite past the cap: err = %v, want ErrInviteLimited", err)
	}
	if _, err := f.svc.InviteMember(ctx, f.fresh(owner), beta.ID, "late@x.com", "", time.UTC, nil, nil); err != nil {
		t.Fatalf("another org's invite: %v", err)
	}
	// One user creating more orgs doesn't multiply the cap.
	gamma, err := f.svc.CreateOrg(ctx, f.fresh(owner), "Gamma")
	if err != nil {
		t.Fatal(err)
	}
	for i := maxInvites + 1; i < maxUserInvites; i++ {
		org := beta.ID
		if i%2 == 0 {
			org = gamma.ID
		}
		if _, err := f.svc.InviteMember(ctx, f.fresh(owner), org, fmt.Sprintf("u%d@x.com", i), "", time.UTC, nil, nil); err != nil {
			t.Fatalf("invite %d: %v", i+1, err)
		}
	}
	if _, err := f.svc.InviteMember(ctx, f.fresh(owner), gamma.ID, "last@x.com", "", time.UTC, nil, nil); !errors.Is(err, ErrInviteLimited) {
		t.Fatalf("invite past the user's cap: err = %v, want ErrInviteLimited", err)
	}
}

