package authsvc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/auth/password"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/config"
)

// testLicense is a license whose kind a test switches, as a key lapsing or
// arriving would.
type testLicense struct{ kind string }

func (l *testLicense) Status() core.LicenseStatus           { return core.LicenseStatus{Kind: l.kind} }
func (l *testLicense) SetKey(context.Context, string) error { return nil }
func (l *testLicense) Move(context.Context) error           { return nil }

// newEnterpriseEnv is an oidcEnv whose provider counts as an enterprise one,
// under a license that starts as Community.
func newEnterpriseEnv(t *testing.T, access AccessPolicy) (*oidcEnv, *testLicense) {
	t.Helper()
	e := newOIDCEnv(t, access)
	lic := &testLicense{kind: "community"}
	e.svc.oidc.Enterprise, e.svc.oidc.License = true, lic
	return e, lic
}

func TestEnterpriseSSOPausedWithoutLicense(t *testing.T) {
	e, lic := newEnterpriseEnv(t, openAccess)
	ctx := context.Background()

	if info := e.svc.OIDCInfo(ctx); !info.Enabled || !info.NeedsLicense || !info.PasswordLogin {
		t.Errorf("info = %+v, want enabled, needs a license, password offered", info)
	}
	if _, _, err := e.svc.StartOIDC(ctx, fakeStation, "/", "", testSetup, ""); !errors.Is(err, ErrOIDCNeedsLicense) {
		t.Fatalf("start without a license: err = %v", err)
	}

	// Any key other than Community unlocks it.
	lic.kind = "early_access"
	if info := e.svc.OIDCInfo(ctx); info.NeedsLicense {
		t.Errorf("info = %+v with a key", info)
	}
	if _, err := e.login(t, verified("sub-1", "alice@example.com"), "", testSetup); err != nil {
		t.Fatalf("login with a key: %v", err)
	}

	// A key lapsing between start and callback refuses the callback.
	authURL, cookie, err := e.svc.StartOIDC(ctx, fakeStation, "/", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	state, code := e.idp.authorize(authURL, verified("sub-1", "alice@example.com"))
	lic.kind = "community"
	if _, err := e.svc.FinishOIDC(ctx, cookie, state, code, "", ""); !errors.Is(err, ErrOIDCNeedsLicense) {
		t.Fatalf("callback after the key lapsed: err = %v", err)
	}
}

// While the provider is paused, the installation operator still signs in
// with a password, even linked to the provider and with RUNWISP_OIDC_ONLY;
// nobody else does.
func TestEnterpriseSSOPausedOperatorKeepsPassword(t *testing.T) {
	e, lic := newEnterpriseEnv(t, AccessPolicy{SignupMode: config.SignupDisabled})
	e.svc.oidc.Provider = mustProviderOnly(t, e)
	ctx := context.Background()
	hash, err := password.Hash("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	verifiedAt := time.Unix(0, 0).UTC()
	for _, u := range []domain.User{
		{ID: "op", Email: "op@example.com", PasswordHash: &hash, EmailVerifiedAt: &verifiedAt, OIDCIssuer: e.idp.srv.URL, OIDCSubject: "sub-op"},
		{ID: "u2", Email: "bob@example.com", PasswordHash: &hash, EmailVerifiedAt: &verifiedAt, OIDCIssuer: e.idp.srv.URL, OIDCSubject: "sub-bob"},
	} {
		e.repo.users[u.ID] = u
		e.repo.usersByEmail[u.Email] = u.ID
	}
	e.repo.operator = "op"

	res, err := e.svc.Login(ctx, "op@example.com", "correct horse battery", "", "", "")
	if err != nil {
		t.Fatalf("operator password login while paused: %v", err)
	}
	sess, _, _ := e.sessions.Lookup(ctx, res.SessionID)
	if !e.svc.RevalidateSession(ctx, sess) {
		t.Error("operator's password session refused while paused")
	}
	if _, err := e.svc.Login(ctx, "bob@example.com", "correct horse battery", "", "", ""); !errors.Is(err, ErrOIDCNeedsLicense) {
		t.Errorf("other user's password login while paused: err = %v, want ErrOIDCNeedsLicense", err)
	}
	if _, err := e.svc.Signup(ctx, "eve@example.com", "hunter2!hunter2", "Eve", "", "", "", ""); !errors.Is(err, ErrOIDCNeedsLicense) {
		t.Errorf("signup while paused: err = %v, want ErrOIDCNeedsLicense", err)
	}

	// With a key the usual rules are back.
	lic.kind = "pro"
	if _, err := e.svc.Login(ctx, "op@example.com", "correct horse battery", "", "", ""); !errors.Is(err, ErrPasswordLoginDisabled) {
		t.Errorf("operator password login with a key: err = %v, want ErrPasswordLoginDisabled", err)
	}
}

// A fresh station with a paused provider and RUNWISP_OIDC_ONLY can still be
// claimed: the first account signs up with a password and the setup token.
func TestEnterpriseSSOPausedSetupWithPassword(t *testing.T) {
	e, _ := newEnterpriseEnv(t, openAccess)
	e.svc.oidc.Provider = mustProviderOnly(t, e)
	ctx := context.Background()
	if _, err := e.svc.Signup(ctx, "op@example.com", "hunter2!hunter2", "Op", "", "", "", "wrong"); !errors.Is(err, ErrSetupRequired) {
		t.Fatalf("setup with a wrong token: err = %v", err)
	}
	if _, err := e.svc.Signup(ctx, "op@example.com", "hunter2!hunter2", "Op", "", "", "", testSetup); err != nil {
		t.Fatalf("setup with a password while paused: %v", err)
	}
}
