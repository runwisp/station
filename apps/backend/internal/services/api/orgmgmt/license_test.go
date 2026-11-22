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
