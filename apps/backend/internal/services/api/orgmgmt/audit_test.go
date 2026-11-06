package orgmgmt

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
)

type auditSink struct {
	orgs    []string
	entries []domain.AuditEntry
}

func (a *auditSink) Record(_ context.Context, orgID string, e domain.AuditEntry) {
	a.orgs = append(a.orgs, orgID)
	a.entries = append(a.entries, e)
}

// A member's role change is recorded with the member's name and the role
// names it now holds.
func TestUpdateMemberRecordsAudit(t *testing.T) {
	f := newFixture(t)
	audit := &auditSink{}
	f.svc.SetAudit(audit)
	ctx := context.Background()
	owner, _ := f.signupUser("a@x.com", "Alice")
	org, _ := f.svc.CreateOrg(ctx, owner, "Acme")
	roles, _ := f.repo.GetRolesByOrgID(ctx, org.ID)
	ids := map[string]string{}
	for _, r := range roles {
		ids[r.Name] = r.ID
	}
	if _, err := f.svc.InviteMember(ctx, f.fresh(owner), org.ID, "bob@x.com", "", time.UTC, []string{ids["Viewer"]}, nil); err != nil {
		t.Fatal(err)
	}
	bob, _ := f.signupUser("bob@x.com", "Bob")
	if _, err := f.svc.AcceptInvite(ctx, bob, f.sender.lastToken()); err != nil {
		t.Fatal(err)
	}
	member, _ := f.repo.GetMemberByOrgUser(ctx, org.ID, bob.UserID)
	audit.entries, audit.orgs = nil, nil

	if _, err := f.svc.UpdateMember(ctx, f.fresh(owner), org.ID, member.ID, []string{ids["Developer"]}, nil); err != nil {
		t.Fatal(err)
	}
	if len(audit.entries) != 1 || audit.orgs[0] != org.ID {
		t.Fatalf("entries = %+v in %v, want one in %s", audit.entries, audit.orgs, org.ID)
	}
	got := audit.entries[0]
	if got.Action != "member.update" || got.TargetKind != "member" || got.TargetID != member.ID || got.TargetName != "Bob" ||
		!slices.Equal(got.Details["roles"].([]string), []string{"Developer"}) {
		t.Fatalf("entry = %+v", got)
	}
}

// A new invite link is recorded against the pending member, by its address.
func TestInviteLinkRecordsAudit(t *testing.T) {
	f := newFixture(t)
	audit := &auditSink{}
	f.svc.SetAudit(audit)
	ctx := context.Background()
	owner, _ := f.signupUser("a@x.com", "Alice")
	org, _ := f.svc.CreateOrg(ctx, owner, "Acme")
	if _, err := f.svc.InviteMember(ctx, f.fresh(owner), org.ID, "bob@x.com", "", time.UTC, nil, nil); err != nil {
		t.Fatal(err)
	}
	member, _ := f.repo.GetMemberByOrgEmail(ctx, org.ID, "bob@x.com")
	audit.entries, audit.orgs = nil, nil

	if _, err := f.svc.InviteLink(ctx, f.fresh(owner), org.ID, member.ID); err != nil {
		t.Fatal(err)
	}
	if len(audit.entries) != 1 {
		t.Fatalf("entries = %+v, want one", audit.entries)
	}
	if got := audit.entries[0]; got.Action != "member.invite_link" || got.TargetID != member.ID || got.TargetName != "bob@x.com" {
		t.Fatalf("entry = %+v", got)
	}
}
