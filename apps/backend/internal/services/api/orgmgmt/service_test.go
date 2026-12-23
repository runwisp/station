package orgmgmt

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/rbac"
)

// tests ------------------------------------------------------------------

func TestCreateOrgProvisionsAndSeedsRoles(t *testing.T) {
	f := newFixture(t)
	sess, _ := f.signupUser("a@x.com", "Alice")

	org, err := f.svc.CreateOrg(context.Background(), sess, "Acme")
	if err != nil {
		t.Fatalf("CreateOrg: %v", err)
	}
	if org.ID == "" {
		t.Fatal("expected non-empty org id")
	}

	if len(f.provisioner.calls) != 1 || f.provisioner.calls[0] != org.ID {
		t.Errorf("provisioner calls = %v, want [%q]", f.provisioner.calls, org.ID)
	}

	roles, _ := f.repo.GetRolesByOrgID(context.Background(), org.ID)
	if len(roles) != len(rbac.DefaultOrgRoles) {
		t.Errorf("seeded roles = %d, want %d", len(roles), len(rbac.DefaultOrgRoles))
	}

	members, _ := f.repo.ListMembersByOrgID(context.Background(), org.ID)
	if len(members) != 1 {
		t.Fatalf("members = %d, want 1", len(members))
	}
	m := members[0]
	if m.UserID == nil || *m.UserID != sess.UserID {
		t.Errorf("member.UserID = %v, want %q", m.UserID, sess.UserID)
	}
	// The creator holds the Owner role and no direct grants of their own.
	if len(m.Permissions) != 0 || !slices.Contains(rbac.ResolvePermissions(m, roles), "*") {
		t.Errorf("owner permissions = %v (roles %v), want only the Owner role's \"*\"", m.Permissions, m.Roles)
	}

	// Active org switched on the session.
	updated := f.sessions.All()[sess.ID]
	if updated.ActiveOrgID != org.ID {
		t.Errorf("active org = %q, want %q", updated.ActiveOrgID, org.ID)
	}
	if len(updated.Permissions) != 1 || updated.Permissions[0] != "*" {
		t.Errorf("session perms = %v, want [\"*\"]", updated.Permissions)
	}
}

// Distinct names can slugify to the same ID; the second org gets a suffixed
// ID instead of colliding on the primary key, and keeps its name verbatim.
func TestCreateOrgSlugCollisionSuffixesID(t *testing.T) {
	f := newFixture(t)
	sess, _ := f.signupUser("a@x.com", "Alice")

	first, err := f.svc.CreateOrg(context.Background(), sess, "Foo")
	if err != nil {
		t.Fatalf("CreateOrg Foo: %v", err)
	}
	second, err := f.svc.CreateOrg(context.Background(), sess, "foo!")
	if err != nil {
		t.Fatalf("CreateOrg foo!: %v", err)
	}
	if first.ID != "foo" || second.ID == first.ID || !strings.HasPrefix(second.ID, "foo-") {
		t.Errorf("ids = %q, %q; want foo and foo-<suffix>", first.ID, second.ID)
	}
	if second.Name != "foo!" {
		t.Errorf("second name = %q, want verbatim foo!", second.Name)
	}
}

// On a provisioning failure the saga is NOT rolled back: the platform row,
// roles, and owner member stay committed with status='provisioning' so a later
// retry can resume them. The half-done org must be invisible to listing.
func TestCreateOrgProvisionFailureLeavesProvisioning(t *testing.T) {
	f := newFixture(t)
	f.provisioner.err = errors.New("boom")
	sess, _ := f.signupUser("a@x.com", "Alice")

	_, err := f.svc.CreateOrg(context.Background(), sess, "Acme")
	if !errors.Is(err, ErrProvisioningFailed) {
		t.Fatalf("CreateOrg err = %v, want ErrProvisioningFailed", err)
	}

	orgs := f.repo.orgsNamed("Acme")
	if len(orgs) != 1 {
		t.Fatalf("orgs named Acme after failure = %v, want 1", orgs)
	}
	org := orgs[0]
	if org.Status != domain.OrgProvisioning {
		t.Errorf("org status = %q, want %q", org.Status, domain.OrgProvisioning)
	}

	// Roles and the owner member are retained for the resume.
	if got, _ := f.repo.GetRolesByOrgID(context.Background(), org.ID); len(got) != len(rbac.DefaultOrgRoles) {
		t.Errorf("roles = %d, want %d (retained for resume)", len(got), len(rbac.DefaultOrgRoles))
	}
	if got, _ := f.repo.ListMembersByOrgID(context.Background(), org.ID); len(got) != 1 {
		t.Errorf("members = %d, want 1 (retained for resume)", len(got))
	}

	// A provisioning org must not surface to the caller's listing.
	listed := f.repo.activeOrgs(sess.UserID)
	if len(listed) != 0 {
		t.Errorf("ListOrgs returned a provisioning org: %v", listed)
	}
}

// A retried CreateOrg with the same name resumes the existing half-provisioned
// org (same ID) rather than allocating a duplicate, re-drives provisioning, and
// flips it to active.
func TestCreateOrgResumesHalfProvisioned(t *testing.T) {
	f := newFixture(t)
	f.provisioner.err = errors.New("boom")
	sess, _ := f.signupUser("a@x.com", "Alice")

	if _, err := f.svc.CreateOrg(context.Background(), sess, "Acme"); !errors.Is(err, ErrProvisioningFailed) {
		t.Fatalf("first CreateOrg err = %v, want ErrProvisioningFailed", err)
	}
	provisioning := f.repo.orgsNamed("Acme")
	if len(provisioning) != 1 {
		t.Fatalf("orgs named Acme after failure = %v, want 1", provisioning)
	}
	first := provisioning[0]

	// Provisioning is now healthy; retry the same create.
	f.provisioner.mu.Lock()
	f.provisioner.err = nil
	f.provisioner.mu.Unlock()

	resumed, err := f.svc.CreateOrg(context.Background(), sess, "Acme")
	if err != nil {
		t.Fatalf("resume CreateOrg: %v", err)
	}
	if resumed.ID != first.ID {
		t.Errorf("resume allocated a new org %q, want same id %q", resumed.ID, first.ID)
	}
	if resumed.Status != domain.OrgActive {
		t.Errorf("resumed org status = %q, want active", resumed.Status)
	}

	// Exactly one org exists for this name (no duplicate allocation).
	if n := len(f.repo.orgsNamed("Acme")); n != 1 {
		t.Errorf("orgs named Acme = %d, want 1", n)
	}

	// Provisioner was invoked on both the failed and the successful attempt.
	f.provisioner.mu.Lock()
	calls := append([]string(nil), f.provisioner.calls...)
	f.provisioner.mu.Unlock()
	if len(calls) != 2 {
		t.Errorf("provisioner calls = %v, want 2", calls)
	}

	// Session now points at the resumed (active) org, and it's visible.
	if got := f.sessions.All()[sess.ID]; got.ActiveOrgID != resumed.ID {
		t.Errorf("active org = %q, want %q", got.ActiveOrgID, resumed.ID)
	}
	listed := f.repo.activeOrgs(sess.UserID)
	if len(listed) != 1 || listed[0].ID != resumed.ID {
		t.Errorf("ListOrgs = %v, want [%q]", listed, resumed.ID)
	}
}

func TestInviteAndAcceptFlow(t *testing.T) {
	f := newFixture(t)
	owner, _ := f.signupUser("a@x.com", "Alice")
	org, err := f.svc.CreateOrg(context.Background(), owner, "Acme")
	if err != nil {
		t.Fatalf("CreateOrg: %v", err)
	}
	roles, _ := f.repo.GetRolesByOrgID(context.Background(), org.ID)
	var devID string
	for _, r := range roles {
		if r.Name == "Developer" {
			devID = r.ID
		}
	}
	if devID == "" {
		t.Fatal("Developer role missing")
	}

	link, err := f.svc.InviteMember(context.Background(), f.fresh(owner), org.ID, "Bob@X.com", " Bob B ", time.UTC, []string{devID}, nil)
	if err != nil {
		t.Fatalf("InviteMember: %v", err)
	}
	pending, err := f.repo.GetMemberByOrgEmail(context.Background(), org.ID, "bob@x.com")
	if err != nil || pending.InvitedName == nil || *pending.InvitedName != "Bob B" {
		t.Fatalf("invited name not persisted: %+v, err %v", pending, err)
	}
	// Inviting the address again renames it, or keeps the name when none is given.
	for _, name := range []string{"Bobby", ""} {
		if link, err = f.svc.InviteMember(context.Background(), f.fresh(owner), org.ID, "bob@x.com", name, time.UTC, []string{devID}, nil); err != nil {
			t.Fatalf("InviteMember again: %v", err)
		}
		pending, err = f.repo.GetMemberByOrgEmail(context.Background(), org.ID, "bob@x.com")
		if err != nil || pending.InvitedName == nil || *pending.InvitedName != "Bobby" {
			t.Fatalf("invited name after inviting as %q again: %+v, err %v, want Bobby", name, pending, err)
		}
	}
	token := f.sender.lastToken()
	if token == "" {
		t.Fatal("no token captured")
	}
	// SMTP is off in the fixture, so the invite succeeds and hands back the link.
	if want := "https://dash.local/invite/" + token; link != want {
		t.Errorf("invite link = %q, want %q", link, want)
	}

	info, err := f.svc.LookupInvite(context.Background(), token)
	if err != nil || info.OrgName != "Acme" || info.Email != "bob@x.com" || info.HasAccount {
		t.Fatalf("LookupInvite before signup = %+v, err %v", info, err)
	}
	if info.InvitedBy != "Alice" || info.RoleName != "Developer" {
		t.Errorf("LookupInvite inviter/role = %q/%q, want Alice/Developer", info.InvitedBy, info.RoleName)
	}
	if counts, err := f.svc.RoleMemberCounts(context.Background(), org.ID, devID); err != nil || counts[devID] != (RoleHolders{Members: 1, Invited: 1}) {
		t.Errorf("Developer holders while invited = %+v, err %v", counts[devID], err)
	}

	// User B signs up and accepts.
	bobSess, _ := f.signupUser("bob@x.com", "Bob")
	if info, _ := f.svc.LookupInvite(context.Background(), token); !info.HasAccount {
		t.Error("LookupInvite after signup: HasAccount = false")
	}
	joined, err := f.svc.AcceptInvite(context.Background(), bobSess, token)
	if err != nil {
		t.Fatalf("AcceptInvite: %v", err)
	}
	if _, err := f.svc.LookupInvite(context.Background(), token); !errors.Is(err, ErrInvalidInviteToken) {
		t.Errorf("LookupInvite of a used token: err = %v, want ErrInvalidInviteToken", err)
	}
	if joined.ID != org.ID {
		t.Errorf("joined org = %q, want %q", joined.ID, org.ID)
	}

	// Bob is now an active member with the developer role.
	bobMember, err := f.repo.GetMemberByOrgUser(context.Background(), org.ID, bobSess.UserID)
	if err != nil {
		t.Fatalf("Bob member missing: %v", err)
	}
	if bobMember.Status != domain.MemberActive {
		t.Errorf("status = %q, want active", bobMember.Status)
	}
	if len(bobMember.Roles) != 1 || bobMember.Roles[0] != devID {
		t.Errorf("roles = %v, want [%q]", bobMember.Roles, devID)
	}

	// Session reflects perms (tasks.* + runners.*).
	updated := f.sessions.All()[bobSess.ID]
	if updated.ActiveOrgID != org.ID {
		t.Errorf("Bob's active org = %q", updated.ActiveOrgID)
	}
	got := strings.Join(updated.Permissions, ",")
	if !strings.Contains(got, "tasks.*") || !strings.Contains(got, "runners.*") {
		t.Errorf("Bob perms missing dev perms: %s", got)
	}
}

func TestInviteEmailedReturnsNoLink(t *testing.T) {
	f := newFixture(t)
	f.sender.emailed = true
	owner, _ := f.signupUser("a@x.com", "Alice")
	org, err := f.svc.CreateOrg(context.Background(), owner, "Acme")
	if err != nil {
		t.Fatal(err)
	}
	link, err := f.svc.InviteMember(context.Background(), f.fresh(owner), org.ID, "bob@x.com", "", time.UTC, nil, nil)
	if err != nil {
		t.Fatalf("InviteMember: %v", err)
	}
	if link != "" {
		t.Errorf("link = %q, want empty when the email was sent", link)
	}
}

// TestCreatorIsAnOrdinaryOwner: with another owner present, the org's
// creator can be demoted and removed like any member, and LastOwner moves to
// whoever is left.
func TestCreatorIsAnOrdinaryOwner(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	alice, _ := f.signupUser("a@x.com", "Alice")
	org, _ := f.svc.CreateOrg(ctx, alice, "Acme")
	bob := f.addOwner(t, org.ID, "bob")
	aliceMember, _ := f.repo.GetMemberByOrgUser(ctx, org.ID, alice.UserID)

	members, _, _, _ := f.svc.ListMembers(ctx, org.ID, domain.MemberListFilter{Limit: 50})
	for _, m := range members {
		if m.LastOwner {
			t.Errorf("member %s LastOwner with two owners", m.Member.ID)
		}
	}
	if _, err := f.svc.UpdateMember(ctx, bob, org.ID, aliceMember.ID, nil, []string{"tasks.read"}); err != nil {
		t.Fatalf("demoting the creator: %v", err)
	}
	if err := f.svc.RemoveMember(ctx, bob, org.ID, aliceMember.ID); err != nil {
		t.Fatalf("removing the creator: %v", err)
	}
	if m, _ := f.svc.GetMember(ctx, org.ID, "bob-member"); !m.LastOwner {
		t.Error("bob is the only owner left but not LastOwner")
	}
}

// Two orgs may share a display name: the second keeps it verbatim and only
// its id is suffixed.
func TestCreateOrgKeepsDuplicateNameVerbatim(t *testing.T) {
	f := newFixture(t)
	alice, _ := f.signupUser("a@x.com", "Alice")
	bob, _ := f.signupUser("b@x.com", "Bob")
	first, err := f.svc.CreateOrg(context.Background(), alice, "Ops")
	if err != nil {
		t.Fatal(err)
	}
	second, err := f.svc.CreateOrg(context.Background(), bob, "Ops")
	if err != nil {
		t.Fatal(err)
	}
	if first.Name != "Ops" || second.Name != "Ops" || first.ID == second.ID {
		t.Errorf("orgs = %q/%q, %q/%q; want both named Ops with distinct ids", first.ID, first.Name, second.ID, second.Name)
	}
}

// MyMember finds the caller's own row and nobody else's.
func TestMyMember(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	alice, _ := f.signupUser("a@x.com", "Alice")
	org, _ := f.svc.CreateOrg(ctx, alice, "Acme")
	m, err := f.svc.MyMember(ctx, org.ID, alice.UserID)
	if err != nil || m.Member.UserID == nil || *m.Member.UserID != alice.UserID || !m.LastOwner {
		t.Fatalf("MyMember = %+v, %v", m, err)
	}
	if _, err := f.svc.MyMember(ctx, org.ID, "stranger"); !errors.Is(err, ErrMemberNotFound) {
		t.Errorf("stranger err = %v, want ErrMemberNotFound", err)
	}
}
