package orgmgmt

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/core"
)

// kindLicense is a license of the given kind; "community" has none in force.
type kindLicense string

func (k kindLicense) Status() core.LicenseStatus         { return core.LicenseStatus{Kind: string(k)} }
func (kindLicense) SetKey(context.Context, string) error { return nil }
func (kindLicense) Move(context.Context) error           { return nil }

// Without a license an org keeps its default roles: no role is created or
// edited and no member gets new permissions of their own, but what a lapsed
// license left behind can still be kept or taken away.
func TestCommunityHasOnlyDefaultRoles(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	alice, _ := f.signupUser("a@x.com", "Alice")
	org, _ := f.svc.CreateOrg(ctx, alice, "Acme")
	bob := f.addOwner(t, org.ID, "bob")
	sess := f.fresh(alice)
	guest := f.roleID(t, org.ID, "Viewer")
	aliceMember, _ := f.repo.GetMemberByOrgUser(ctx, org.ID, alice.UserID)
	if _, err := f.svc.UpdateMember(ctx, bob, org.ID, aliceMember.ID, []string{guest}, []string{"tasks.read", "logs.read"}); err != nil {
		t.Fatal(err)
	}

	f.svc.SetLicense(kindLicense("community"))
	if _, err := f.svc.CreateRole(ctx, sess, org.ID, "Ops", "", []string{"tasks.read"}); !errors.Is(err, ErrUnlicensed) {
		t.Errorf("create role: err = %v, want ErrUnlicensed", err)
	}
	if _, err := f.svc.UpdateRole(ctx, bob, org.ID, guest, "Viewer", "", []string{"tasks.read"}); !errors.Is(err, ErrUnlicensed) {
		t.Errorf("update role: err = %v, want ErrUnlicensed", err)
	}
	if _, err := f.svc.InviteMember(ctx, bob, org.ID, "x@x.com", "", time.UTC, []string{guest}, []string{"tasks.read"}); !errors.Is(err, ErrUnlicensed) {
		t.Errorf("invite with permissions: err = %v, want ErrUnlicensed", err)
	}
	if _, err := f.svc.InviteMember(ctx, bob, org.ID, "x@x.com", "", time.UTC, []string{guest}, nil); err != nil {
		t.Errorf("invite with a default role: %v", err)
	}
	if _, err := f.svc.UpdateMember(ctx, bob, org.ID, aliceMember.ID, []string{guest}, []string{"tasks.read", "runners.read"}); !errors.Is(err, ErrUnlicensed) {
		t.Errorf("new member permission: err = %v, want ErrUnlicensed", err)
	}
	if _, err := f.svc.UpdateMember(ctx, bob, org.ID, aliceMember.ID, []string{guest}, []string{"tasks.read"}); err != nil {
		t.Errorf("dropping a member permission: %v", err)
	}

	f.svc.SetLicense(nil)
	if _, err := f.svc.CreateRole(ctx, sess, org.ID, "Ops", "", nil); !errors.Is(err, ErrUnlicensed) {
		t.Errorf("no license wired: err = %v, want ErrUnlicensed", err)
	}
}
