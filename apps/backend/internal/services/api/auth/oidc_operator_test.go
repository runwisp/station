package authsvc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/auth/password"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/config"
)

// A provider that vouches for the operator's address, verified or not, gets
// no account: only the operator's own signed-in session links it.
func TestOIDCOperatorLinkedOnlyFromTheirSession(t *testing.T) {
	for _, verifiedEmail := range []bool{true, false} {
		e := newOIDCEnv(t, AccessPolicy{SignupMode: config.SignupDisabled})
		hash := "x"
		op := domain.User{ID: "op", Email: "op@example.com", PasswordHash: &hash}
		if verifiedEmail {
			at := time.Unix(0, 0).UTC()
			op.EmailVerifiedAt = &at
		}
		e.repo.users[op.ID] = op
		e.repo.usersByEmail[op.Email] = op.ID
		e.repo.operator = op.ID

		for _, link := range []string{"", "someone-else"} {
			if _, err := e.loginAs(t, verified("sub-1", op.Email), "", "", link); !errors.Is(err, ErrOIDCOperatorLink) {
				t.Fatalf("verified=%v link=%q: err = %v, want ErrOIDCOperatorLink", verifiedEmail, link, err)
			}
		}
		if u := e.repo.users["op"]; u.OIDCSubject != "" || u.PasswordHash == nil {
			t.Fatalf("verified=%v: operator account changed: %+v", verifiedEmail, u)
		}

		res, err := e.loginAs(t, verified("sub-1", op.Email), "", "", op.ID)
		if err != nil || res.User.ID != op.ID {
			t.Fatalf("verified=%v: link from the operator's session: %+v, %v", verifiedEmail, res, err)
		}
		if u := e.repo.users["op"]; !e.svc.SSOLinked(u) || u.PasswordHash == nil {
			t.Errorf("verified=%v: operator not linked, or their password taken: %+v", verifiedEmail, u)
		}
	}
}

// With RUNWISP_OIDC_ONLY the operator keeps the password form until their
// account is linked; nobody else gets it.
func TestOIDCOnlyOperatorPasswordUntilLinked(t *testing.T) {
	e := newOIDCEnv(t, AccessPolicy{SignupMode: config.SignupDisabled})
	e.svc.oidc.Provider = mustProviderOnly(t, e)
	ctx := context.Background()
	hash, err := password.Hash("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Unix(0, 0).UTC()
	for _, u := range []domain.User{
		{ID: "op", Email: "op@example.com", PasswordHash: &hash, EmailVerifiedAt: &at},
		{ID: "u2", Email: "bob@example.com", PasswordHash: &hash, EmailVerifiedAt: &at},
	} {
		e.repo.users[u.ID] = u
		e.repo.usersByEmail[u.Email] = u.ID
	}
	e.repo.operator = "op"

	if !e.svc.OIDCInfo(ctx).PasswordLogin {
		t.Fatal("password form hidden from the unlinked operator")
	}
	res, err := e.svc.Login(ctx, "op@example.com", "correct horse battery", "", "", "")
	if err != nil {
		t.Fatalf("unlinked operator password login: %v", err)
	}
	sess, _, _ := e.sessions.Lookup(ctx, res.SessionID)
	if !e.svc.RevalidateSession(ctx, sess) {
		t.Error("unlinked operator's password session refused")
	}
	if _, err := e.svc.Login(ctx, "bob@example.com", "correct horse battery", "", "", ""); !errors.Is(err, ErrPasswordLoginDisabled) {
		t.Errorf("other user's password login: err = %v, want ErrPasswordLoginDisabled", err)
	}

	if _, err := e.loginAs(t, verified("sub-op", "op@example.com"), "", "", "op"); err != nil {
		t.Fatalf("operator links: %v", err)
	}
	if e.svc.OIDCInfo(ctx).PasswordLogin {
		t.Error("password form still offered once the operator is linked")
	}
	if _, err := e.svc.Login(ctx, "op@example.com", "correct horse battery", "", "", ""); !errors.Is(err, ErrPasswordLoginDisabled) {
		t.Errorf("linked operator password login: err = %v, want ErrPasswordLoginDisabled", err)
	}
}
