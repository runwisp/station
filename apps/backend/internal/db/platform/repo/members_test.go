package platformrepo

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/db/dbtest"
	"github.com/runwisp/station-backend/internal/domain"
)

// Only an active member's verified address counts, and only in their org.
func TestIsVerifiedMemberEmail(t *testing.T) {
	ctx := t.Context()
	r := New(dbtest.Platform(t), nil)
	now := time.Now()
	for _, id := range []string{"a", "b"} {
		if _, err := r.InsertOrganization(ctx, domain.Organization{ID: id, Name: id, Status: domain.OrgActive, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	users := []struct {
		id, email string
		verified  bool
		status    domain.MemberStatus
	}{
		{"u1", "ok@x.example", true, domain.MemberActive},
		{"u2", "unverified@x.example", false, domain.MemberActive},
		{"u3", "invited@x.example", true, domain.MemberInvited},
	}
	for _, u := range users {
		user := domain.User{ID: u.id, Name: u.id, Email: u.email, CreatedAt: now, UpdatedAt: now}
		if u.verified {
			user.EmailVerifiedAt = &now
		}
		if _, err := r.InsertUser(ctx, user); err != nil {
			t.Fatal(err)
		}
		if _, err := r.InsertMember(ctx, domain.Member{ID: "m" + u.id, OrgID: "a", UserID: &u.id, Status: u.status, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		org, email string
		want       bool
	}{
		{"a", "ok@x.example", true},
		{"b", "ok@x.example", false},
		{"a", "unverified@x.example", false},
		{"a", "invited@x.example", false},
		{"a", "nobody@x.example", false},
	} {
		if got, err := r.IsVerifiedMemberEmail(ctx, tc.org, tc.email); err != nil || got != tc.want {
			t.Errorf("%s %s: got %v, %v; want %v", tc.org, tc.email, got, err, tc.want)
		}
	}
}

// The member page walks one org in id order, joins the user, and filters by
// name/email substring (any case) and role; the count ignores the cursor.
func TestMemberPage(t *testing.T) {
	ctx := t.Context()
	r := New(dbtest.Platform(t), nil)
	now := time.Now()
	for _, id := range []string{"a", "b"} {
		if _, err := r.InsertOrganization(ctx, domain.Organization{ID: id, Name: id, Status: domain.OrgActive, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 5 {
		uid := fmt.Sprintf("u%d", i)
		if _, err := r.InsertUser(ctx, domain.User{ID: uid, Name: fmt.Sprintf("User %d", i), Email: uid + "@x.example", CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		m := domain.Member{ID: fmt.Sprintf("m%d", i), OrgID: "a", UserID: &uid, Status: domain.MemberActive, UpdatedAt: now}
		if i%2 == 0 {
			m.Roles = []string{"ops"}
		}
		if _, err := r.InsertMember(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	invited := "Guest@Y.example"
	if _, err := r.InsertMember(ctx, domain.Member{ID: "m9", OrgID: "a", InvitedEmail: &invited, Status: domain.MemberInvited, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	other := "u0"
	if _, err := r.InsertMember(ctx, domain.Member{ID: "m0b", OrgID: "b", UserID: &other, Status: domain.MemberActive, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}

	walk := func(f domain.MemberListFilter) (ids []string) {
		f.Limit = 2
		for {
			page, err := r.ListMemberPage(ctx, "a", f)
			if err != nil {
				t.Fatal(err)
			}
			for _, it := range page {
				ids = append(ids, it.Member.ID)
			}
			if len(page) < f.Limit {
				return ids
			}
			f.After = page[len(page)-1].Member.ID
		}
	}
	for _, tc := range []struct {
		f    domain.MemberListFilter
		want string
	}{
		{domain.MemberListFilter{}, "m0 m1 m2 m3 m4 m9"},
		{domain.MemberListFilter{Q: "USER 3"}, "m3"},
		{domain.MemberListFilter{Q: "guest@y"}, "m9"},
		{domain.MemberListFilter{Role: "ops"}, "m0 m2 m4"},
	} {
		got := strings.Join(walk(tc.f), " ")
		if got != tc.want {
			t.Errorf("%+v: got %q, want %q", tc.f, got, tc.want)
		}
		if n, err := r.CountMembers(ctx, "a", tc.f, 100); err != nil || n != len(strings.Fields(tc.want)) {
			t.Errorf("%+v: count %d, %v", tc.f, n, err)
		}
	}
	page, err := r.ListMemberPage(ctx, "a", domain.MemberListFilter{Limit: 1})
	if err != nil || len(page) != 1 || page[0].User == nil || page[0].User.Email != "u0@x.example" {
		t.Fatalf("first row user = %+v, %v", page, err)
	}
	if n, _ := r.CountMembers(ctx, "a", domain.MemberListFilter{}, 3); n != 3 {
		t.Errorf("capped count = %d, want 3", n)
	}
}

// Owners count direct and role-granted `*`, active members only; role holder
// counts split out pending invites; roles page by name.
func TestOwnerAndRoleCounts(t *testing.T) {
	ctx := t.Context()
	r := New(dbtest.Platform(t), nil)
	now := time.Now()
	if _, err := r.InsertOrganization(ctx, domain.Organization{ID: "a", Name: "a", Status: domain.OrgActive, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	for _, role := range []domain.Role{
		{ID: "r-own", OrgID: "a", Name: "Owner", Permissions: []string{"*"}, UpdatedAt: now},
		{ID: "r-dev", OrgID: "a", Name: "Developer", Description: "Builds tasks", Permissions: []string{"tasks.read"}, UpdatedAt: now},
	} {
		if _, err := r.InsertRole(ctx, role); err != nil {
			t.Fatal(err)
		}
	}
	mail := "x@y.example"
	for _, m := range []domain.Member{
		{ID: "m1", OrgID: "a", Roles: []string{"r-own"}, Status: domain.MemberActive},
		{ID: "m2", OrgID: "a", Permissions: []string{"*"}, Roles: []string{"r-dev"}, Status: domain.MemberActive},
		{ID: "m3", OrgID: "a", Roles: []string{"r-own", "r-dev"}, Status: domain.MemberInvited, InvitedEmail: &mail},
		{ID: "m4", OrgID: "a", Roles: []string{"r-dev"}, Status: domain.MemberActive},
	} {
		m.UpdatedAt = now
		if _, err := r.InsertMember(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := r.CountOwners(ctx, "a", []string{"r-own"}, 10); err != nil || n != 2 {
		t.Errorf("owners = %d, %v; want 2", n, err)
	}
	if n, _ := r.CountOwners(ctx, "a", nil, 10); n != 1 {
		t.Errorf("direct owners = %d, want 1", n)
	}
	if n, _ := r.CountActiveMembers(ctx, "a", 10); n != 3 {
		t.Errorf("active = %d, want 3", n)
	}
	counts, err := r.RoleHolderCounts(ctx, "a", []string{"r-own", "r-dev"})
	if err != nil || counts["r-own"] != (domain.RoleHolders{Members: 2, Invited: 1}) || counts["r-dev"] != (domain.RoleHolders{Members: 3, Invited: 1}) {
		t.Errorf("holders = %+v, %v", counts, err)
	}
	if page, err := r.ListRolePage(ctx, "a", "", "", 1); err != nil || len(page) != 1 || page[0].Name != "Developer" {
		t.Fatalf("first role page = %+v, %v", page, err)
	}
	if page, _ := r.ListRolePage(ctx, "a", "", "Developer", 5); len(page) != 1 || page[0].Name != "Owner" {
		t.Errorf("second role page = %+v", page)
	}
	if n, _ := r.CountRoles(ctx, "a", "BUILDS", 5); n != 1 {
		t.Errorf("roles matching description = %d, want 1", n)
	}
}

// My invites list only pending invites to the address whose org is active and
// whose link is live, in id order; the count matches.
func TestMyInvitePage(t *testing.T) {
	ctx := t.Context()
	r := New(dbtest.Platform(t), nil)
	now := time.Now()
	mail := "me@x.example"
	for _, o := range []struct {
		id     string
		status domain.OrgStatus
		live   bool
	}{{"a", domain.OrgActive, true}, {"b", domain.OrgActive, true}, {"c", domain.OrgActive, false}, {"d", domain.OrgDeleted, true}, {"e", domain.OrgActive, true}} {
		if _, err := r.InsertOrganization(ctx, domain.Organization{ID: o.id, Name: "Org " + o.id, Status: o.status, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		exp := now.Add(time.Hour)
		if !o.live {
			exp = now.Add(-time.Hour)
		}
		if _, err := r.InsertVerification(ctx, domain.Verification{ID: "v" + o.id, Identifier: "invite:" + o.id + ":" + mail, Value: "h" + o.id, ExpiresAt: exp, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		status := domain.MemberInvited
		if o.id == "e" {
			status = domain.MemberActive
		}
		if _, err := r.InsertMember(ctx, domain.Member{ID: "m" + o.id, OrgID: o.id, InvitedEmail: &mail, Status: status, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	first, err := r.ListMyInvitePage(ctx, mail, now, "", 1)
	if err != nil || len(first) != 1 || first[0].ID != "ma" || first[0].OrgName != "Org a" {
		t.Fatalf("first page = %+v, %v", first, err)
	}
	if rest, _ := r.ListMyInvitePage(ctx, mail, now, "ma", 10); len(rest) != 1 || rest[0].ID != "mb" {
		t.Errorf("second page = %+v", rest)
	}
	if n, err := r.CountMyInvites(ctx, mail, now, 10); err != nil || n != 2 {
		t.Errorf("count = %d, %v; want 2", n, err)
	}
}

// A user's orgs page by name then id, skip orgs and memberships that aren't
// active, and filter by name substring in any case.
func TestUserOrgPage(t *testing.T) {
	ctx := t.Context()
	r := New(dbtest.Platform(t), nil)
	now := time.Now()
	uid := "u1"
	if _, err := r.InsertUser(ctx, domain.User{ID: uid, Name: "U", Email: "u@x.example", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	for _, o := range []struct {
		id, name string
		status   domain.OrgStatus
		member   domain.MemberStatus
	}{
		{"o1", "Beta", domain.OrgActive, domain.MemberActive},
		{"o2", "Alpha", domain.OrgActive, domain.MemberActive},
		{"o3", "Alpha", domain.OrgActive, domain.MemberActive},
		{"o4", "Gamma", domain.OrgDeleted, domain.MemberActive},
		{"o5", "Delta", domain.OrgActive, domain.MemberInvited},
		{"o6", "Alpine", domain.OrgProvisioning, domain.MemberActive},
	} {
		if _, err := r.InsertOrganization(ctx, domain.Organization{ID: o.id, Name: o.name, Status: o.status, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if _, err := r.InsertMember(ctx, domain.Member{ID: "m" + o.id, OrgID: o.id, UserID: &uid, Status: o.member, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	var got []string
	afterName, afterID := "", ""
	for {
		page, err := r.ListUserOrgPage(ctx, uid, "", afterName, afterID, 2)
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range page {
			got = append(got, o.ID)
		}
		if len(page) < 2 {
			break
		}
		afterName, afterID = page[len(page)-1].Name, page[len(page)-1].ID
	}
	if strings.Join(got, " ") != "o2 o3 o1" {
		t.Errorf("walk = %v, want o2 o3 o1", got)
	}
	if n, err := r.CountUserOrgs(ctx, uid, "ALP", 10); err != nil || n != 2 {
		t.Errorf("count ALP = %d, %v; want 2", n, err)
	}
}

// An org counts as owned through `*` held directly or through one of that
// org's roles; another org's owner role, an invite or a lesser role doesn't.
func TestCountOwnedOrgs(t *testing.T) {
	ctx := t.Context()
	r := New(dbtest.Platform(t), nil)
	now := time.Now()
	uid := "u1"
	if _, err := r.InsertUser(ctx, domain.User{ID: uid, Name: "U", Email: "u@x.example", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"o1", "o2", "o3", "o4", "o5"} {
		if _, err := r.InsertOrganization(ctx, domain.Organization{ID: id, Name: id, Status: domain.OrgActive, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	for _, role := range []domain.Role{
		{ID: "own2", OrgID: "o2", Name: "Owner", Permissions: []string{"*"}, UpdatedAt: now},
		{ID: "view3", OrgID: "o3", Name: "Viewer", Permissions: []string{"tasks:read"}, UpdatedAt: now},
	} {
		if _, err := r.InsertRole(ctx, role); err != nil {
			t.Fatal(err)
		}
	}
	for _, m := range []domain.Member{
		{ID: "m1", OrgID: "o1", Permissions: []string{"*"}, Status: domain.MemberActive},       // owner directly
		{ID: "m2", OrgID: "o2", Roles: []string{"own2"}, Status: domain.MemberActive},          // owner by role
		{ID: "m3", OrgID: "o3", Roles: []string{"view3", "own2"}, Status: domain.MemberActive}, // o2's role
		{ID: "m4", OrgID: "o4", Permissions: []string{"*"}, Status: domain.MemberInvited},
		{ID: "m5", OrgID: "o5", Permissions: []string{"tasks:read"}, Status: domain.MemberActive},
	} {
		m.UserID, m.UpdatedAt = &uid, now
		if _, err := r.InsertMember(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := r.CountOwnedOrgs(ctx, uid, 10); err != nil || n != 2 {
		t.Fatalf("CountOwnedOrgs = %d, %v; want 2", n, err)
	}
	if n, _ := r.CountOwnedOrgs(ctx, uid, 1); n != 1 {
		t.Errorf("capped at 1: %d", n)
	}
}
