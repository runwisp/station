package authsvc

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc/oidctest"

	"github.com/runwisp/station-backend/internal/auth/oidc"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/config"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/testutil"
)

const (
	fakeClientID     = "station"
	fakeClientSecret = "s3cret"
	fakeStation      = "http://station.test"
)

// fakeIdP is an in-process OpenID Connect provider: discovery and JWKS from
// oidctest, plus a token endpoint that checks the client secret, the
// redirect URI and the PKCE verifier, and issues signed ID tokens.
type fakeIdP struct {
	t     *testing.T
	srv   *httptest.Server
	key   *rsa.PrivateKey
	clock timex.Clock

	mu    sync.Mutex
	codes map[string]fakeGrant
	// refreshTokens holds the live refresh tokens; each use rotates one.
	refreshTokens map[string]bool
	refuseRefresh bool
	// noRefresh makes the provider issue no refresh tokens.
	noRefresh bool
}

type fakeGrant struct {
	challenge, redirectURI string
	claims                 map[string]any
}

func newFakeIdP(t *testing.T, clock timex.Clock) *fakeIdP {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeIdP{t: t, key: key, clock: clock, codes: map[string]fakeGrant{}, refreshTokens: map[string]bool{}}
	disc := &oidctest.Server{PublicKeys: []oidctest.PublicKey{{PublicKey: key.Public(), KeyID: "k1", Algorithm: "RS256"}}}
	mux := http.NewServeMux()
	mux.HandleFunc("/token", f.token)
	mux.Handle("/", disc)
	f.srv = httptest.NewServer(mux)
	disc.SetIssuer(f.srv.URL)
	t.Cleanup(f.srv.Close)
	return f
}

// authorize plays the user signing in at the provider: it takes the URL the
// station redirected to and returns the code the provider would send back
// with claims in the ID token (nonce taken from the request unless claims
// sets one).
func (f *fakeIdP) authorize(authURL string, claims map[string]any) (state, code string) {
	f.t.Helper()
	u, err := url.Parse(authURL)
	if err != nil {
		f.t.Fatal(err)
	}
	q := u.Query()
	if q.Get("client_id") != fakeClientID || q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" {
		f.t.Fatalf("unexpected authorization request %s", u.RawQuery)
	}
	full := map[string]any{
		"iss": f.srv.URL, "aud": fakeClientID, "nonce": q.Get("nonce"),
		"iat": f.clock.Now().Unix(), "exp": f.clock.Now().Add(time.Hour).Unix(),
	}
	for k, v := range claims {
		full[k] = v
	}
	code = rand.Text()
	f.mu.Lock()
	f.codes[code] = fakeGrant{challenge: q.Get("code_challenge"), redirectURI: q.Get("redirect_uri"), claims: full}
	f.mu.Unlock()
	return q.Get("state"), code
}

func (f *fakeIdP) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	id, secret, ok := r.BasicAuth()
	if !ok {
		id, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	}
	if id != fakeClientID || secret != fakeClientSecret {
		oauthError(w, http.StatusUnauthorized, "invalid_client")
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		g, ok := f.codes[r.PostForm.Get("code")]
		delete(f.codes, r.PostForm.Get("code"))
		sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
		if !ok || g.redirectURI != r.PostForm.Get("redirect_uri") || base64.RawURLEncoding.EncodeToString(sum[:]) != g.challenge {
			oauthError(w, http.StatusBadRequest, "invalid_grant")
			return
		}
		raw, _ := json.Marshal(g.claims)
		f.issue(w, oidctest.SignIDToken(f.key, "k1", "RS256", string(raw)))
	case "refresh_token":
		rt := r.PostForm.Get("refresh_token")
		if f.refuseRefresh || !f.refreshTokens[rt] {
			oauthError(w, http.StatusBadRequest, "invalid_grant")
			return
		}
		delete(f.refreshTokens, rt)
		f.issue(w, "")
	default:
		oauthError(w, http.StatusBadRequest, "unsupported_grant_type")
	}
}

// issue writes a token response; the caller holds f.mu.
func (f *fakeIdP) issue(w http.ResponseWriter, idToken string) {
	resp := map[string]any{"access_token": rand.Text(), "token_type": "Bearer", "expires_in": 300}
	if idToken != "" {
		resp["id_token"] = idToken
	}
	if !f.noRefresh {
		rt := rand.Text()
		f.refreshTokens[rt] = true
		resp["refresh_token"] = rt
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func oauthError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, `{"error":"`+code+`"}`)
}

// fakeOIDCSessions is the session table's single sign-on columns.
type fakeOIDCSessions struct {
	refresh map[string]*string
	at      map[string]time.Time
}

func (f *fakeOIDCSessions) SetOIDC(_ context.Context, sid string, rt *string, at time.Time) error {
	f.refresh[sid], f.at[sid] = rt, at
	return nil
}

func (f *fakeOIDCSessions) OIDC(_ context.Context, sid string) (*string, time.Time, bool, error) {
	at, ok := f.at[sid]
	return f.refresh[sid], at, ok, nil
}

// lookup is what the session store's Lookup reports for sid.
func (f *fakeOIDCSessions) lookup(sid string) core.Session {
	return core.Session{ID: sid, RevalidateAt: f.at[sid]}
}

func (f *fakeRepo) GetUserByOIDC(_ context.Context, issuer, subject string) (domain.User, error) {
	for _, u := range f.users {
		if u.OIDCIssuer == issuer && u.OIDCSubject == subject {
			return u, nil
		}
	}
	return domain.User{}, errNotFound
}

func (f *fakeRepo) SetUserOIDCCheckedAt(_ context.Context, userID string, at *time.Time) error {
	if f.oidcCheckedAt == nil {
		f.oidcCheckedAt = map[string]*time.Time{}
	}
	f.oidcCheckedAt[userID] = at
	return nil
}

func (f *fakeRepo) LinkUserOIDC(_ context.Context, userID, issuer, subject string, now time.Time) error {
	u := f.users[userID]
	u.OIDCIssuer, u.OIDCSubject = issuer, subject
	if u.EmailVerifiedAt == nil {
		u.EmailVerifiedAt = &now
	}
	f.users[userID] = u
	return nil
}

func (f *fakeRepo) TakeOverUserOIDC(ctx context.Context, userID, email, issuer, subject string, now time.Time) (bool, error) {
	u := f.users[userID]
	if u.Email != email || u.EmailVerifiedAt != nil || (u.OIDCIssuer == issuer && u.OIDCSubject != "") {
		return false, nil
	}
	_ = f.DeleteAPITokensByCreatorAll(ctx, userID)
	if f.sessions != nil {
		_ = f.sessions.RevokeAllForUser(ctx, userID)
	}
	u.PasswordHash = nil
	f.users[userID] = u
	return true, f.LinkUserOIDC(ctx, userID, issuer, subject, now)
}

type oidcEnv struct {
	svc      *Service
	repo     *fakeRepo
	sessions *testutil.Sessions
	oidcSess *fakeOIDCSessions
	idp      *fakeIdP
	clock    *timex.FakeClock
}

func newOIDCEnv(t *testing.T, access AccessPolicy, domains ...string) *oidcEnv {
	t.Helper()
	svc, repo, _, sessions, _ := newSvcWithAccess(t, "", access)
	clock := timex.NewFakeAt(time.Now())
	svc.clock = clock
	idp := newFakeIdP(t, clock)
	cfg := config.OIDCConfig{
		Issuer: idp.srv.URL, ClientID: fakeClientID, ClientSecret: fakeClientSecret,
		Name: "Test", Scopes: "openid email profile", AllowedDomains: domains,
	}
	logger := slog.New(slog.DiscardHandler)
	p, err := oidc.New(context.Background(), cfg, "test-secret-0123456789abcdef0123456789", clock, logger)
	if err != nil {
		t.Fatal(err)
	}
	oidcSess := &fakeOIDCSessions{refresh: map[string]*string{}, at: map[string]time.Time{}}
	repo.sessions = sessions
	svc.EnableOIDC(OIDCDeps{Provider: p, Users: repo, Sessions: oidcSess, Logger: logger})
	return &oidcEnv{svc: svc, repo: repo, sessions: sessions, oidcSess: oidcSess, idp: idp, clock: clock}
}

// login runs a whole sign-in: start, the provider's consent, callback.
func (e *oidcEnv) login(t *testing.T, claims map[string]any, invite, setup string) (OIDCLoginResult, error) {
	t.Helper()
	return e.loginAs(t, claims, invite, setup, "")
}

// loginAs is login started from link's signed-in session.
func (e *oidcEnv) loginAs(t *testing.T, claims map[string]any, invite, setup, link string) (OIDCLoginResult, error) {
	t.Helper()
	ctx := context.Background()
	authURL, cookie, err := e.svc.StartOIDC(ctx, fakeStation, "/tasks?x=1", invite, setup, link)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if got := mustQuery(t, authURL, "redirect_uri"); got != fakeStation+OIDCCallbackPath {
		t.Fatalf("redirect_uri = %q", got)
	}
	state, code := e.idp.authorize(authURL, claims)
	return e.svc.FinishOIDC(ctx, cookie, state, code, "1.2.3.4", "ua/1")
}

func mustQuery(t *testing.T, raw, key string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u.Query().Get(key)
}
