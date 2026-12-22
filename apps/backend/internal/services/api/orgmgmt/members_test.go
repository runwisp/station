package orgmgmt

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
)

func TestUpdateMemberRefreshesSessionPerms(t *testing.T) {
	f := newFixture(t)
	owner, _ := f.signupUser("a@x.com", "Alice")
	org, _ := f.svc.CreateOrg(context.Background(), owner, "Acme")
	roles, _ := f.repo.GetRolesByOrgID(context.Background(), org.ID)
	var devID, guestID string
	for _, r := range roles {
		switch r.Name {
		case "Developer":
			devID = r.ID
		case "Viewer":
			guestID = r.ID
		}
	}

	// Invite Bob as Viewer and accept.
	if _, err := f.svc.InviteMember(context.Background(), f.fresh(owner), org.ID, "bob@x.com", "", time.UTC, []string{guestID}, nil); err != nil {
		t.Fatalf("Invite: %v", err)
	}
	bobSess, _ := f.signupUser("bob@x.com", "Bob")
	if _, err := f.svc.AcceptInvite(context.Background(), bobSess, f.sender.lastToken()); err != nil {
		t.Fatalf("Accept: %v", err)
	}

	bobMember, _ := f.repo.GetMemberByOrgUser(context.Background(), org.ID, bobSess.UserID)
	updated, err := f.svc.UpdateMember(context.Background(), f.fresh(owner), org.ID, bobMember.ID, []string{devID}, nil)
	if err != nil {
		t.Fatalf("UpdateMember: %v", err)
	}
	if len(updated.Member.Roles) != 1 || updated.Member.Roles[0] != devID {
		t.Errorf("roles = %v, want [%q]", updated.Member.Roles, devID)
	}
	if updated.User == nil || updated.User.Email != "bob@x.com" {
		t.Errorf("UpdateMember should embed user info, got %+v", updated.User)
	}

	sess := f.sessions.All()[bobSess.ID]
	got := strings.Join(sess.Permissions, ",")
	if !strings.Contains(got, "tasks.*") {
		t.Errorf("Bob's session perms not refreshed: %s", got)
	}
}

func TestUpdateMemberRevokesAPITokensOnDemotion(t *testing.T) {
	f := newFixture(t)
	owner, _ := f.signupUser("a@x.com", "Alice")
	org, _ := f.svc.CreateOrg(context.Background(), owner, "Acme")
	roles, _ := f.repo.GetRolesByOrgID(context.Background(), org.ID)
	var devID, guestID string
	for _, r := range roles {
		switch r.Name {
		case "Developer":
			devID = r.ID
		case "Viewer":
			guestID = r.ID
		}
	}

	if _, err := f.svc.InviteMember(context.Background(), f.fresh(owner), org.ID, "bob@x.com", "", time.UTC, []string{devID}, nil); err != nil {
		t.Fatalf("Invite: %v", err)
	}
	bobSess, _ := f.signupUser("bob@x.com", "Bob")
	if _, err := f.svc.AcceptInvite(context.Background(), bobSess, f.sender.lastToken()); err != nil {
		t.Fatalf("Accept: %v", err)
	}
	bobSess = f.fresh(bobSess)
	if _, _, err := f.svc.CreateAPIToken(context.Background(), bobSess, org.ID, "ci", []string{"tasks.run"}, 0); err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	reader, _, err := f.svc.CreateAPIToken(context.Background(), bobSess, org.ID, "dashboard", []string{"tasks.read"}, 0)
	if err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}

	bobMember, _ := f.repo.GetMemberByOrgUser(context.Background(), org.ID, bobSess.UserID)
	if _, err := f.svc.UpdateMember(context.Background(), f.fresh(owner), org.ID, bobMember.ID, []string{guestID}, nil); err != nil {
		t.Fatalf("UpdateMember: %v", err)
	}
	// tasks.run is beyond Viewer and goes; tasks.read is still held and stays.
	if _, ok := f.repo.apiTokens[reader.ID]; len(f.repo.apiTokens) != 1 || !ok {
		t.Fatalf("tokens after demotion = %v, want only %s", f.repo.apiTokens, reader.ID)
	}
}

func TestUpdateRoleRevokesAPITokensOnReducedPermissions(t *testing.T) {
	f := newFixture(t)
	owner, _ := f.signupUser("a@x.com", "Alice")
	org, _ := f.svc.CreateOrg(context.Background(), owner, "Acme")
	roles, _ := f.repo.GetRolesByOrgID(context.Background(), org.ID)
	var dev domain.Role
	for _, r := range roles {
		if r.Name == "Developer" {
			dev = r
		}
	}

	if _, err := f.svc.InviteMember(context.Background(), f.fresh(owner), org.ID, "bob@x.com", "", time.UTC, []string{dev.ID}, nil); err != nil {
		t.Fatalf("Invite: %v", err)
	}
	bobSess, _ := f.signupUser("bob@x.com", "Bob")
	if _, err := f.svc.AcceptInvite(context.Background(), bobSess, f.sender.lastToken()); err != nil {
		t.Fatalf("Accept: %v", err)
	}
	bobSess = f.fresh(bobSess)
	if _, _, err := f.svc.CreateAPIToken(context.Background(), bobSess, org.ID, "ci", []string{"tasks.run"}, 0); err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	reader, _, err := f.svc.CreateAPIToken(context.Background(), bobSess, org.ID, "dashboard", []string{"tasks.read"}, 0)
	if err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}

	if _, err := f.svc.UpdateRole(context.Background(), f.fresh(owner), org.ID, dev.ID, dev.Name, dev.Description, []string{"tasks.read"}); err != nil {
		t.Fatalf("UpdateRole: %v", err)
	}
	if _, ok := f.repo.apiTokens[reader.ID]; len(f.repo.apiTokens) != 1 || !ok {
		t.Fatalf("tokens after role reduction = %v, want only %s", f.repo.apiTokens, reader.ID)
	}
}

func TestDeleteRoleRejectsWhenAssigned(t *testing.T) {
	f := newFixture(t)
	owner, _ := f.signupUser("a@x.com", "Alice")
	org, _ := f.svc.CreateOrg(context.Background(), owner, "Acme")
	roles, _ := f.repo.GetRolesByOrgID(context.Background(), org.ID)
	var devID string
	for _, r := range roles {
		if r.Name == "Developer" {
			devID = r.ID
		}
	}

	// Invite Bob with Developer role.
	if _, err := f.svc.InviteMember(context.Background(), f.fresh(owner), org.ID, "bob@x.com", "", time.UTC, []string{devID}, nil); err != nil {
		t.Fatalf("Invite: %v", err)
	}
	bobSess, _ := f.signupUser("bob@x.com", "Bob")
	if _, err := f.svc.AcceptInvite(context.Background(), bobSess, f.sender.lastToken()); err != nil {
		t.Fatalf("Accept: %v", err)
	}

	if err := f.svc.DeleteRole(context.Background(), f.fresh(owner), org.ID, devID); !errors.Is(err, ErrRoleStillAssigned) {
		t.Errorf("err = %v, want ErrRoleStillAssigned", err)
	}
}

// A role manager can't delete a role holding permissions they lack, even an
// unassigned one, the same ceiling UpdateRole enforces.
func TestDeleteRoleRequiresHeldPermissions(t *testing.T) {
	f := newFixture(t)
	owner, _ := f.signupUser("a@x.com", "Alice")
	org, _ := f.svc.CreateOrg(context.Background(), owner, "Acme")
	devID := f.roleID(t, org.ID, "Developer")
	carol := core.Session{ID: "carol.s", UserID: "carol", ActiveOrgID: org.ID, Permissions: []string{"org.manage.roles"}}

	if err := f.svc.DeleteRole(context.Background(), carol, org.ID, devID); !errors.Is(err, ErrPermissionNotHeld) {
		t.Fatalf("err = %v, want ErrPermissionNotHeld", err)
	}
	if err := f.svc.DeleteRole(context.Background(), f.fresh(owner), org.ID, devID); err != nil {
		t.Fatalf("owner delete: %v", err)
	}
}

func TestRemoveLastOwnerRejected(t *testing.T) {
	f := newFixture(t)
	owner, _ := f.signupUser("a@x.com", "Alice")
	org, _ := f.svc.CreateOrg(context.Background(), owner, "Acme")

	// Owner is the only member and only one with `*`. Removing or demoting
	// them must fail.
	members, _ := f.repo.ListMembersByOrgID(context.Background(), org.ID)
	if len(members) != 1 {
		t.Fatalf("members = %d, want 1", len(members))
	}
	// Use a different "session" that's not the owner so we bypass self-edit
	// guard; simulate another admin attempting the removal.
	otherSess := core.Session{ID: "other.x", UserID: "other", Permissions: []string{"*"}}
	if err := f.svc.RemoveMember(context.Background(), otherSess, org.ID, members[0].ID); !errors.Is(err, ErrLastOwner) {
		t.Errorf("RemoveMember err = %v, want ErrLastOwner", err)
	}
	if _, err := f.svc.UpdateMember(context.Background(), otherSess, org.ID, members[0].ID, nil, nil); !errors.Is(err, ErrLastOwner) {
		t.Errorf("UpdateMember err = %v, want ErrLastOwner", err)
	}
}

// TestOwnersRemovingEachOtherKeepOne: two owners each pass the pre-check
// (two owners exist), but the other's removal commits first, so the second
// must still be refused inside its transaction.
func TestOwnersRemovingEachOtherKeepOne(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	owner, _ := f.signupUser("a@x.com", "Alice")
	org, _ := f.svc.CreateOrg(ctx, owner, "Acme")
	members, _ := f.repo.ListMembersByOrgID(ctx, org.ID)
	alice := members[0]
	bobUser := "bob"
	bob := domain.Member{ID: "m-bob", OrgID: org.ID, UserID: &bobUser, Status: domain.MemberActive, Permissions: []string{"*"}}
	f.repo.members[bob.ID] = bob

	f.repo.beforeTx = func() {
		f.repo.beforeTx = nil
		delete(f.repo.members, bob.ID) // Alice removed Bob a moment ago.
	}
	bobSess := core.Session{ID: "bob.x", UserID: bobUser, Permissions: []string{"*"}}
	if err := f.svc.RemoveMember(ctx, bobSess, org.ID, alice.ID); !errors.Is(err, ErrLastOwner) {
		t.Fatalf("RemoveMember err = %v, want ErrLastOwner", err)
	}
}

// TestRemoveLastRoleOnlyOwnerRejected pins the effective-permission lockout
// guard: a member who is an owner ONLY via the Owner role (empty direct
// permissions) must still be protected as the last owner. Counting direct
// permissions alone would treat such a member as a non-owner and let the org
// be locked out of all administration.
func TestRemoveLastRoleOnlyOwnerRejected(t *testing.T) {
	f := newFixture(t)
	alice, _ := f.signupUser("a@x.com", "Alice")
	org, _ := f.svc.CreateOrg(context.Background(), alice, "Acme")
	var ownerRoleID string
	roles, _ := f.repo.GetRolesByOrgID(context.Background(), org.ID)
	for _, r := range roles {
		if r.Name == "Owner" {
			ownerRoleID = r.ID
		}
	}
	if ownerRoleID == "" {
		t.Fatal("no Owner role seeded")
	}

	// Bob is an owner via the Owner role only: no direct "*".
	bobUID := "bob"
	bob, err := f.repo.InsertMember(context.Background(), domain.Member{
		ID:          "bob-member",
		OrgID:       org.ID,
		UserID:      &bobUID,
		Roles:       []string{ownerRoleID},
		Permissions: []string{},
		Status:      domain.MemberActive,
	})
	if err != nil {
		t.Fatalf("InsertMember: %v", err)
	}

	admin := core.Session{ID: "admin.x", UserID: "admin", Permissions: []string{"*"}}
	members, _ := f.repo.ListMembersByOrgID(context.Background(), org.ID)
	var aliceMemberID string
	for _, m := range members {
		if m.UserID != nil && *m.UserID == alice.UserID {
			aliceMemberID = m.ID
		}
	}

	// Two effective owners (Alice direct-"*", Bob role-only): removing Alice is
	// allowed.
	if err := f.svc.RemoveMember(context.Background(), admin, org.ID, aliceMemberID); err != nil {
		t.Fatalf("removing Alice with a second owner present: %v", err)
	}
	// Bob is now the sole effective owner, via role only. Removing him must be
	// refused, or the org is locked out.
	if err := f.svc.RemoveMember(context.Background(), admin, org.ID, bob.ID); !errors.Is(err, ErrLastOwner) {
		t.Errorf("removing last role-only owner: err = %v, want ErrLastOwner", err)
	}
}

func TestSelfEditGuard(t *testing.T) {
	f := newFixture(t)
	owner, _ := f.signupUser("a@x.com", "Alice")
	org, _ := f.svc.CreateOrg(context.Background(), owner, "Acme")
	members, _ := f.repo.ListMembersByOrgID(context.Background(), org.ID)
	if err := f.svc.RemoveMember(context.Background(), owner, org.ID, members[0].ID); !errors.Is(err, ErrSelfEdit) {
		t.Errorf("RemoveMember err = %v, want ErrSelfEdit", err)
	}
	if _, err := f.svc.UpdateMember(context.Background(), owner, org.ID, members[0].ID, nil, nil); !errors.Is(err, ErrSelfEdit) {
		t.Errorf("UpdateMember err = %v, want ErrSelfEdit", err)
	}
}

func TestInvalidPermissionRejected(t *testing.T) {
	f := newFixture(t)
	owner, _ := f.signupUser("a@x.com", "Alice")
	org, _ := f.svc.CreateOrg(context.Background(), owner, "Acme")

	_, err := f.svc.CreateRole(context.Background(), f.fresh(owner), org.ID, "Custom", "", []string{"tasks.execute"})
	if !errors.Is(err, ErrInvalidPermission) {
		t.Errorf("err = %v, want ErrInvalidPermission", err)
	}
}

// TestCannotOutrankCaller pins the grant ceiling: a member manager without
// `*` can't hand out, strip or remove access above their own.
func TestCannotOutrankCaller(t *testing.T) {
	f := newFixture(t)
	alice, _ := f.signupUser("a@x.com", "Alice")
	org, _ := f.svc.CreateOrg(context.Background(), alice, "Acme")
	f.addOwner(t, org.ID, "bob")
	ownerRoleID := f.roleID(t, org.ID, "Owner")
	carol := core.Session{ID: "carol.s", UserID: "carol", ActiveOrgID: org.ID, Permissions: []string{"members.read", "members.manage"}}
	ctx := context.Background()

	if _, err := f.svc.InviteMember(ctx, carol, org.ID, "x@x.com", "", time.UTC, nil, []string{"*"}); !errors.Is(err, ErrPermissionNotHeld) {
		t.Errorf("invite with *: err = %v, want ErrPermissionNotHeld", err)
	}
	if _, err := f.svc.InviteMember(ctx, carol, org.ID, "x@x.com", "", time.UTC, []string{ownerRoleID}, nil); !errors.Is(err, ErrPermissionNotHeld) {
		t.Errorf("invite as Owner: err = %v, want ErrPermissionNotHeld", err)
	}
	if _, err := f.svc.InviteMember(ctx, carol, org.ID, "x@x.com", "", time.UTC, nil, []string{"members.read"}); err != nil {
		t.Errorf("invite within own access: %v", err)
	}
	if _, err := f.svc.UpdateMember(ctx, carol, org.ID, "bob-member", nil, nil); !errors.Is(err, ErrPermissionNotHeld) {
		t.Errorf("demote owner: err = %v, want ErrPermissionNotHeld", err)
	}
	if err := f.svc.RemoveMember(ctx, carol, org.ID, "bob-member"); !errors.Is(err, ErrPermissionNotHeld) {
		t.Errorf("remove owner: err = %v, want ErrPermissionNotHeld", err)
	}
	if _, err := f.svc.CreateRole(ctx, carol, org.ID, "Boss", "", []string{"*"}); !errors.Is(err, ErrPermissionNotHeld) {
		t.Errorf("create * role: err = %v, want ErrPermissionNotHeld", err)
	}
}

// TestUpdateOwnRoleRejected: editing a role you hold is a self-edit.
func TestUpdateOwnRoleRejected(t *testing.T) {
	f := newFixture(t)
	alice, _ := f.signupUser("a@x.com", "Alice")
	org, _ := f.svc.CreateOrg(context.Background(), alice, "Acme")
	sess := f.fresh(alice)

	if _, err := f.svc.UpdateRole(context.Background(), sess, org.ID, f.roleID(t, org.ID, "Owner"), "Owner", "", []string{"*"}); !errors.Is(err, ErrSelfEdit) {
		t.Errorf("own role: err = %v, want ErrSelfEdit", err)
	}
	if _, err := f.svc.UpdateRole(context.Background(), sess, org.ID, f.roleID(t, org.ID, "Viewer"), "Viewer", "", []string{"tasks.read"}); err != nil {
		t.Errorf("other role: %v", err)
	}
}
