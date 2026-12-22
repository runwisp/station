package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/platform/config"
	"github.com/runwisp/station-backend/internal/testutil"
)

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
	store := testutil.NewSessions(nil)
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
	store := testutil.NewSessions(nil)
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
	store := testutil.NewSessions(map[string]core.Session{sess.ID: sess})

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
