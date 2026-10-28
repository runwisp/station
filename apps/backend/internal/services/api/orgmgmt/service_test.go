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
	updated := f.sessions.byID[sess.ID]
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

	org, err := f.repo.GetOrganizationByName(context.Background(), "Acme")
	if err != nil {
		t.Fatalf("org row missing after failure: %v", err)
	}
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
	listed, _ := f.repo.ListOrganizationsByUserID(context.Background(), sess.UserID)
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
	first, err := f.repo.GetOrganizationByName(context.Background(), "Acme")
	if err != nil {
		t.Fatalf("provisioning org missing: %v", err)
	}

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
	if n, _ := f.repo.countOrganizationsByName(context.Background(), "Acme"); n != 1 {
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
	if got := f.sessions.byID[sess.ID]; got.ActiveOrgID != resumed.ID {
		t.Errorf("active org = %q, want %q", got.ActiveOrgID, resumed.ID)
	}
	listed, _ := f.repo.ListOrganizationsByUserID(context.Background(), sess.UserID)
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

