package authsvc

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/auth/magiclink"
	"github.com/runwisp/station-backend/internal/auth/oidc"
	"github.com/runwisp/station-backend/internal/auth/password"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/config"
)

var openAccess = AccessPolicy{SignupMode: config.SignupOpen}

func verified(sub, email string) map[string]any {
	return map[string]any{"sub": sub, "email": email, "email_verified": true, "name": "Alice"}
}

func TestOIDCLinksExistingUserByEmail(t *testing.T) {
	e := newOIDCEnv(t, AccessPolicy{SignupMode: config.SignupDisabled})
	hash := "x"
	verifiedAt := time.Unix(0, 0).UTC()
	existing := domain.User{ID: "u1", Name: "Alice", Email: "alice@example.com", PasswordHash: &hash, EmailVerifiedAt: &verifiedAt}
	e.repo.users[existing.ID] = existing
	e.repo.usersByEmail[existing.Email] = existing.ID
	ctx := context.Background()
	earlier, _ := e.sessions.Create(ctx, existing, "", "", "", nil)

	res, err := e.login(t, verified("sub-1", "Alice@Example.com"), "", testSetup)
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	// A verified account is only linked: nothing of a takeover happens.
	if _, ok, _ := e.sessions.Lookup(ctx, earlier); !ok {
		t.Error("linking a verified account ended its other sessions")
	}
	if got := e.repo.users["u1"].PasswordHash; got == nil || *got != hash || len(e.repo.apiTokensRevoked) != 0 {
		t.Errorf("linking a verified account touched its password or tokens: %v, %v", got, e.repo.apiTokensRevoked)
	}
	if res.User.ID != "u1" || res.SessionID == "" || res.Next != "/tasks?x=1" {
		t.Fatalf("result = %+v", res)
	}
	u := e.repo.users["u1"]
	if u.OIDCIssuer != e.idp.srv.URL || u.OIDCSubject != "sub-1" || u.EmailVerifiedAt == nil {
		t.Errorf("user not linked: %+v", u)
	}
	if len(e.repo.users) != 1 {
		t.Errorf("users = %d, want the existing one only", len(e.repo.users))
	}
	if rt := e.oidcSess.refresh[res.SessionID]; rt == nil || *rt == "" {
		t.Error("refresh token not stored with the session")
	}
}

// Anyone can put an unproven address on their own account. The identity that
// proves it owns the address takes the account over, as a password reset
// would: the squatter's session, API tokens and password stop working.
func TestOIDCTakesOverUnverifiedAccount(t *testing.T) {
	e := newOIDCEnv(t, AccessPolicy{SignupMode: config.SignupDisabled})
	hash, err := password.Hash("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	squatter := domain.User{ID: "u1", Name: "Mallory", Email: "alice@example.com", PasswordHash: &hash}
	e.repo.users[squatter.ID] = squatter
	e.repo.usersByEmail[squatter.Email] = squatter.ID
	ctx := context.Background()
	old, err := e.svc.Login(ctx, squatter.Email, "correct horse battery", "", "")
	if err != nil {
		t.Fatalf("squatter login: %v", err)
	}

	res, err := e.login(t, verified("sub-1", "alice@example.com"), "", testSetup)
	if err != nil {
		t.Fatalf("owner login: %v", err)
	}
	if res.User.ID != "u1" || res.SessionID == "" {
		t.Fatalf("result = %+v", res)
	}
	if _, ok, _ := e.sessions.Lookup(ctx, res.SessionID); !ok {
		t.Error("owner's session missing")
	}
	if _, ok, _ := e.sessions.Lookup(ctx, old.SessionID); ok {
		t.Error("squatter's session survived the takeover")
	}
	if len(e.repo.apiTokensRevoked) != 1 || e.repo.apiTokensRevoked[0] != "u1" {
		t.Errorf("api tokens revoked for %v, want [u1]", e.repo.apiTokensRevoked)
	}
	if _, err := e.svc.Login(ctx, squatter.Email, "correct horse battery", "", ""); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("squatter's password after takeover: err = %v, want ErrInvalidCredentials", err)
	}
	u := e.repo.users["u1"]
	if u.OIDCSubject != "sub-1" || u.EmailVerifiedAt == nil || u.PasswordHash != nil {
		t.Errorf("user not taken over: %+v", u)
	}
}

func TestOIDCSecondLoginMatchesBySubject(t *testing.T) {
	e := newOIDCEnv(t, openAccess)
	first, err := e.login(t, verified("sub-1", "alice@example.com"), "", testSetup)
	if err != nil {
		t.Fatalf("first login: %v", err)
	}
	// The address changed at the provider; the subject did not.
	second, err := e.login(t, verified("sub-1", "alice@new.example.com"), "", testSetup)
	if err != nil {
		t.Fatalf("second login: %v", err)
	}
	if second.User.ID != first.User.ID || len(e.repo.users) != 1 {
		t.Errorf("second login user %q, first %q, %d users", second.User.ID, first.User.ID, len(e.repo.users))
	}
}

func TestOIDCRefusesUnverifiedEmail(t *testing.T) {
	e := newOIDCEnv(t, openAccess)
	claims := verified("sub-1", "alice@example.com")
	claims["email_verified"] = false
	if _, err := e.login(t, claims, "", testSetup); !errors.Is(err, oidc.ErrEmailUnverified) {
		t.Fatalf("err = %v, want ErrEmailUnverified", err)
	}
	if len(e.repo.users) != 0 || len(e.sessions.byID) != 0 {
		t.Error("refused sign-in left a user or session behind")
	}
}

func TestOIDCRefusesDomainNotAllowed(t *testing.T) {
	e := newOIDCEnv(t, openAccess, "example.com")
	if _, err := e.login(t, verified("sub-1", "mallory@evil.test"), "", testSetup); !errors.Is(err, oidc.ErrDomainNotAllowed) {
		t.Fatalf("err = %v, want ErrDomainNotAllowed", err)
	}
	if _, err := e.login(t, verified("sub-2", "bob@example.com"), "", testSetup); err != nil {
		t.Fatalf("allowed domain refused: %v", err)
	}
}

func TestOIDCSignupRules(t *testing.T) {
	e := newOIDCEnv(t, AccessPolicy{SignupMode: config.SignupInviteOnly})

	// The first account needs the setup token, carried through start.
	if _, err := e.login(t, verified("sub-0", "owner@example.com"), "", ""); !errors.Is(err, ErrSetupRequired) {
		t.Fatalf("first account without setup token: err = %v", err)
	}
	link, err := e.svc.ArmSetup(context.Background(), fakeStation, "")
	if err != nil || link == "" {
		t.Fatalf("ArmSetup = %q, %v", link, err)
	}
	if _, err := e.login(t, verified("sub-0", "owner@example.com"), "", mustQuery(t, link, "setup")); err != nil {
		t.Fatalf("first account with setup token: %v", err)
	}

	// Invite-only: no invite, no account.
	if _, err := e.login(t, verified("sub-1", "bob@example.com"), "", ""); !errors.Is(err, ErrSignupInviteOnly) {
		t.Fatalf("no invite: err = %v, want ErrSignupInviteOnly", err)
	}
	// An invite for this address creates it.
	e.repo.verifications["v1"] = domain.Verification{
		ID: "v1", Identifier: "invite:org1:bob@example.com",
		Value: magiclink.TokenHash("tok1.payload"), ExpiresAt: time.Now().Add(time.Hour),
	}
	res, err := e.login(t, verified("sub-1", "bob@example.com"), "tok1.payload", "")
	if err != nil {
		t.Fatalf("invited: %v", err)
	}
	if res.User.EmailVerifiedAt == nil || res.User.PasswordHash != nil {
		t.Errorf("created user = %+v, want verified and passwordless", res.User)
	}
}

func TestOIDCRefusesStateOrNonceMismatch(t *testing.T) {
	e := newOIDCEnv(t, openAccess)
	ctx := context.Background()

	authURL, cookie, err := e.svc.StartOIDC(ctx, fakeStation, "/", "", "")
	if err != nil {
		t.Fatal(err)
	}
	_, code := e.idp.authorize(authURL, verified("sub-1", "alice@example.com"))
	if _, err := e.svc.FinishOIDC(ctx, cookie, "forged-state", code, "", ""); !errors.Is(err, oidc.ErrInvalidFlow) {
		t.Fatalf("state mismatch: err = %v, want ErrInvalidFlow", err)
	}

	authURL, cookie, err = e.svc.StartOIDC(ctx, fakeStation, "/", "", "")
	if err != nil {
		t.Fatal(err)
	}
	claims := verified("sub-1", "alice@example.com")
	claims["nonce"] = "replayed-nonce"
	state, code := e.idp.authorize(authURL, claims)
	if _, err := e.svc.FinishOIDC(ctx, cookie, state, code, "", ""); !errors.Is(err, oidc.ErrInvalidToken) {
		t.Fatalf("nonce mismatch: err = %v, want ErrInvalidToken", err)
	}
	if len(e.sessions.byID) != 0 {
		t.Error("refused sign-in started a session")
	}
}

func TestOIDCRefreshFailureEndsSession(t *testing.T) {
	e := newOIDCEnv(t, openAccess)
	ctx := context.Background()
	res, err := e.login(t, verified("sub-1", "alice@example.com"), "", testSetup)
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	session := func() core.Session {
		sess := e.oidcSess.lookup(res.SessionID)
		sess.UserID = res.User.ID
		return sess
	}
	if !e.svc.RevalidateSession(ctx, session()) {
		t.Fatal("fresh session refused")
	}

	// Due: the provider renews (and rotates) the refresh token.
	e.clock.Advance(61 * time.Minute)
	before := *e.oidcSess.refresh[res.SessionID]
	if !e.svc.RevalidateSession(ctx, session()) {
		t.Fatal("renewable session refused")
	}
	if *e.oidcSess.refresh[res.SessionID] == before || !e.oidcSess.at[res.SessionID].After(e.clock.Now()) {
		t.Error("renewal did not store the rotated token and the next check time")
	}
	if at := e.repo.oidcCheckedAt[res.User.ID]; at == nil || !at.Equal(e.clock.Now()) {
		t.Errorf("renewal recorded checked-at %v, want now", at)
	}

