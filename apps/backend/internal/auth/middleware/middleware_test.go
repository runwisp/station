package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/config"
)

// fakeSessionStore implements core.SessionStore for unit tests.
type fakeSessionStore struct {
	sessions map[string]core.Session
}

func newFakeStore(sessions map[string]core.Session) *fakeSessionStore {
	return &fakeSessionStore{sessions: sessions}
}

func (f *fakeSessionStore) Create(_ context.Context, _ domain.User, _, _, _ string, _ []string) (string, error) {
	return "", nil
}
func (f *fakeSessionStore) Lookup(_ context.Context, id string) (core.Session, bool, error) {
	s, ok := f.sessions[id]
	return s, ok, nil
}
func (f *fakeSessionStore) Revoke(_ context.Context, _ string) error           { return nil }
func (f *fakeSessionStore) RevokeAllForUser(_ context.Context, _ string) error { return nil }
func (f *fakeSessionStore) RefreshPermissions(_ context.Context, _ string, _ []string) error {
	return nil
}
func (f *fakeSessionStore) RefreshPermissionsForOrg(_ context.Context, _, _ string, _ []string) error {
	return nil
}
func (f *fakeSessionStore) UpdateActiveOrg(_ context.Context, _, _ string, _ []string) error {
	return nil
}

func testCfg() config.AuthConfig {
	return config.AuthConfig{
		SecretKey:  "test-secret",
		CookieName: "runwisp_session",
	}
}

func testSession() core.Session {
	return core.Session{
		ID:        "user1.shortid1",
		UserID:    "user1",
		ExpiresAt: time.Now().Add(time.Hour),
	}
}

func TestAuth_NoCookie(t *testing.T) {
	store := newFakeStore(nil)
	var injected bool
	h := Auth(store, testCfg())(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, injected = SessionFromContext(r.Context())
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	h.ServeHTTP(httptest.NewRecorder(), req)

	if injected {
		t.Error("session should not be injected when no cookie present")
	}
}

func TestAuth_InvalidSession(t *testing.T) {
	store := newFakeStore(nil)
	var injected bool
	h := Auth(store, testCfg())(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, injected = SessionFromContext(r.Context())
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(&http.Cookie{Name: "runwisp_session", Value: "bogus.sessionid"})
	h.ServeHTTP(httptest.NewRecorder(), req)

	if injected {
		t.Error("session should not be injected for unknown session ID")
	}
}

func TestAuth_ValidSession(t *testing.T) {
	sess := testSession()
	store := newFakeStore(map[string]core.Session{sess.ID: sess})

	var got core.Session
	var ok bool
	h := Auth(store, testCfg())(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, ok = SessionFromContext(r.Context())
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(&http.Cookie{Name: "runwisp_session", Value: sess.ID})
	h.ServeHTTP(httptest.NewRecorder(), req)

	if !ok {
		t.Fatal("expected session to be injected")
	}
	if got.UserID != sess.UserID {
		t.Errorf("UserID = %q, want %q", got.UserID, sess.UserID)
	}
}
