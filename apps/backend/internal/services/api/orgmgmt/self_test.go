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
	f.repo.Users[user.ID] = user

	if mine, _, _, err := f.svc.ListMyInvites(ctx, mallory, "", 50); err != nil || len(mine) != 0 {
		t.Fatalf("ListMyInvites = %+v, %v; want none", mine, err)
	}
	var inviteID string
	for _, m := range f.repo.Members {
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

// A withdrawn invite's link must not come back to life when the address is
// invited again (with new grants), and a declined one leaves no live link
// that could still sign up an account on an invite-only station.
func TestWithdrawnInviteLinksDie(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	owner, _ := f.signupUser("a@x.com", "Alice")
	acme, err := f.svc.CreateOrg(ctx, owner, "Acme")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.InviteMember(ctx, f.fresh(owner), acme.ID, "bob@x.com", "", time.UTC, nil, nil); err != nil {
		t.Fatal(err)
	}
	old := f.sender.lastToken()
	m, err := f.repo.GetMemberByOrgEmail(ctx, acme.ID, "bob@x.com")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.svc.RemoveMember(ctx, f.fresh(owner), acme.ID, m.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.InviteMember(ctx, f.fresh(owner), acme.ID, "bob@x.com", "", time.UTC, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.LookupInvite(ctx, old); !errors.Is(err, ErrInvalidInviteToken) {
		t.Fatalf("withdrawn link after a re-invite: err = %v, want ErrInvalidInviteToken", err)
	}
	if _, err := f.svc.LookupInvite(ctx, f.sender.lastToken()); err != nil {
		t.Fatalf("new link: %v", err)
	}

	bob, _ := f.signupUser("bob@x.com", "Bob")
	invites, _, _, err := f.svc.ListMyInvites(ctx, bob, "", 50)
	if err != nil || len(invites) != 1 {
		t.Fatalf("ListMyInvites = %+v, %v", invites, err)
	}
	if err := f.svc.DeclineMyInvite(ctx, bob, invites[0].ID); err != nil {
		t.Fatal(err)
	}
	f.repo.Lock()
	defer f.repo.Unlock()
	if n := len(f.repo.Verifications); n != 0 {
		t.Fatalf("%d invite links live after decline", n)
	}
}

// A member's pending invites go with them, removed or leaving: otherwise they
// could invite an address of their own and accept it afterwards. Other
// members' invites stay.
func TestInvitesWithdrawnWithTheirSender(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	alice, _ := f.signupUser("a@x.com", "Alice")
	org, err := f.svc.CreateOrg(ctx, alice, "Acme")
	if err != nil {
		t.Fatal(err)
	}
	bob := f.addOwner(t, org.ID, "bob")
	carol := f.addOwner(t, org.ID, "carol")
	for sess, addr := range map[*core.Session]string{&alice: "keep@x.com", &bob: "bob2@x.com", &carol: "carol2@x.com"} {
		s := *sess
		if sess == &alice {
			s = f.fresh(alice)
		}
		if _, err := f.svc.InviteMember(ctx, s, org.ID, addr, "", time.UTC, nil, nil); err != nil {
			t.Fatalf("invite %s: %v", addr, err)
		}
	}
	if err := f.svc.RemoveMember(ctx, f.fresh(alice), org.ID, "bob-member"); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.LeaveOrg(ctx, carol, org.ID); err != nil {
		t.Fatal(err)
	}
	for addr, want := range map[string]int{"keep@x.com": 1, "bob2@x.com": 0, "carol2@x.com": 0} {
		got := 0
		for _, m := range f.repo.Members {
			if m.Status == domain.MemberInvited && m.InvitedEmail != nil && *m.InvitedEmail == addr {
				got++
			}
		}
		if got != want {
			t.Errorf("%s: %d pending invites, want %d", addr, got, want)
		}
	}
}

// A demoted member's pending invites above their new access are withdrawn,
// as on removal: otherwise they could invite an address of their own before
// the demotion and accept it after, getting the old access back. Both ways
// to demote are covered: editing the member and editing their role.
func TestInvitesAboveSenderWithdrawnOnDemotion(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	alice, _ := f.signupUser("a@x.com", "Alice")
	org, err := f.svc.CreateOrg(ctx, alice, "Acme")
	if err != nil {
		t.Fatal(err)
	}
	ownerRole := f.roleID(t, org.ID, "Owner")
	bob := f.addOwner(t, org.ID, "bob")
	if _, err := f.svc.InviteMember(ctx, bob, org.ID, "bob-alt@x.com", "", time.UTC, []string{ownerRole}, nil); err != nil {
		t.Fatalf("bob invites: %v", err)
	}
	// Bob's invite of a viewer stays: he still holds that.
	if _, err := f.svc.InviteMember(ctx, bob, org.ID, "viewer@x.com", "", time.UTC, nil, []string{"tasks.read"}); err != nil {
		t.Fatalf("bob invites viewer: %v", err)
	}

	lead, err := f.svc.CreateRole(ctx, f.fresh(alice), org.ID, "Lead", "", []string{"members.manage.invite", "tasks.*"})
	if err != nil {
		t.Fatal(err)
	}
	carolID := "carol"
	if _, err := f.repo.InsertMember(ctx, domain.Member{ID: "carol-member", OrgID: org.ID, UserID: &carolID,
		Roles: []string{lead.ID}, Permissions: []string{}, Status: domain.MemberActive}); err != nil {
		t.Fatal(err)
	}
	carol := core.Session{ID: "carol.s", UserID: carolID, ActiveOrgID: org.ID, Permissions: lead.Permissions}
	if _, err := f.svc.InviteMember(ctx, carol, org.ID, "carol-alt@x.com", "", time.UTC, nil, []string{"tasks.*"}); err != nil {
		t.Fatalf("carol invites: %v", err)
	}

	if _, err := f.svc.UpdateMember(ctx, f.fresh(alice), org.ID, "bob-member", nil, []string{"tasks.read"}); err != nil {
		t.Fatalf("demote bob: %v", err)
	}
	if _, err := f.svc.UpdateRole(ctx, f.fresh(alice), org.ID, lead.ID, "Lead", "", []string{"members.manage.invite", "tasks.read"}); err != nil {
		t.Fatalf("narrow carol's role: %v", err)
	}

	for addr, want := range map[string]bool{"bob-alt@x.com": false, "viewer@x.com": true, "carol-alt@x.com": false} {
		_, err := f.repo.GetMemberByOrgEmail(ctx, org.ID, addr)
		if pending := err == nil; pending != want {
			t.Errorf("%s pending = %v, want %v", addr, pending, want)
		}
	}
	alt, _ := f.signupUser("bob-alt@x.com", "Bob Alt")
	invites, _, _, _ := f.svc.ListMyInvites(ctx, alt, "", 50)
	for _, inv := range invites {
		if _, err := f.svc.AcceptMyInvite(ctx, alt, inv.ID); err == nil {
			t.Fatal("bob's alt account joined as owner after bob's demotion")
		}
	}
}

// Someone invited at a second address, who moves their account to it, is a
// member already: accepting keeps their membership and drops the invite.
func TestAcceptInviteWhenAlreadyMember(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	owner, user := f.signupUser("a@x.com", "Alice")
	acme, err := f.svc.CreateOrg(ctx, owner, "Acme")
	if err != nil {
		t.Fatal(err)
	}
	before, _ := f.repo.GetMemberByOrgUser(ctx, acme.ID, owner.UserID)
	for _, accept := range []func(core.Session) (domain.Organization, error){
		func(sess core.Session) (domain.Organization, error) {
			mine, _, _, _ := f.svc.ListMyInvites(ctx, sess, "", 50)
			return f.svc.AcceptMyInvite(ctx, sess, mine[0].ID)
		},
		func(sess core.Session) (domain.Organization, error) {
			return f.svc.AcceptInvite(ctx, sess, f.sender.lastToken())
		},
	} {
		if _, err := f.svc.InviteMember(ctx, f.fresh(owner), acme.ID, "alice2@x.com", "", time.UTC, nil, nil); err != nil {
			t.Fatal(err)
		}
		moved := user
		moved.Email = "alice2@x.com"
		f.repo.Users[user.ID] = moved
		if org, err := accept(f.fresh(owner)); err != nil || org.ID != acme.ID {
			t.Fatalf("accept = %+v, %v", org, err)
		}
		f.repo.Users[user.ID] = user
		after, err := f.repo.GetMemberByOrgUser(ctx, acme.ID, owner.UserID)
		if err != nil || after.ID != before.ID {
			t.Fatalf("membership = %+v, %v; want %+v", after, err, before)
		}
		if len(f.repo.Members) != 1 || len(f.repo.Verifications) != 0 {
			t.Fatalf("left: members %v, links %v", f.repo.Members, f.repo.Verifications)
		}
	}
}
