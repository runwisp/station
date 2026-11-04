package router

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/core"
)

// An open stream ends once its caller no longer passes auth, and the probe
// starts from no session: the one the stream opened with doesn't count.
func TestRecheckEndsStreamOnRefusal(t *testing.T) {
	streamRecheck = 5 * time.Millisecond
	defer func() { streamRecheck = 20 * time.Second }()

	var signedIn atomic.Bool
	signedIn.Store(true)
	auth := chi.Middlewares{func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if signedIn.Load() {
				r = r.WithContext(middleware.WithSession(r.Context(), core.Session{UserID: "u"}))
			}
			next.ServeHTTP(w, r)
		})
	}}
	allowed := func(r *http.Request) bool {
		_, ok := middleware.SessionFromContext(r.Context())
		return ok
	}
	ended := make(chan struct{})
	h := recheck(auth, allowed)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
		close(ended)
	}))
	req := httptest.NewRequest(http.MethodGet, "/stream", nil)
	req = req.WithContext(middleware.WithSession(context.Background(), core.Session{UserID: "u"}))
	go h.ServeHTTP(httptest.NewRecorder(), req)

	select {
	case <-ended:
		t.Fatal("stream ended while the caller was still allowed")
	case <-time.After(50 * time.Millisecond):
	}
	signedIn.Store(false)
	select {
	case <-ended:
	case <-time.After(time.Second):
		t.Fatal("stream still open after the caller lost access")
	}
}

// A session holds at most maxSessionStreams streams open and gets 429 past
// it, while another session of the org still gets in; a closed stream frees
// its slot.
func TestStreamLimitPerSession(t *testing.T) {
	release, entered := make(chan struct{}), make(chan struct{}, maxSessionStreams+1)
	mux := chi.NewRouter()
	mux.With(streamLimit()).Get("/orgs/{orgId}/stream", func(w http.ResponseWriter, r *http.Request) {
		entered <- struct{}{}
		<-release
	})
	open := func(sess string) chan int {
		code := make(chan int, 1)
		req := httptest.NewRequest(http.MethodGet, "/orgs/o/stream", nil)
		req = req.WithContext(middleware.WithSession(context.Background(), core.Session{ID: sess}))
		go func() {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			code <- rec.Code
		}()
		return code
	}
	var held []chan int
	for range maxSessionStreams {
		held = append(held, open("flood"))
	}
	for range maxSessionStreams {
		<-entered
	}
	if c := <-open("flood"); c != http.StatusTooManyRequests {
		t.Fatalf("stream past the session's cap: %d, want 429", c)
	}
	other := open("calm")
	close(release)
	if c := <-other; c != http.StatusOK {
		t.Fatalf("another session's stream: %d, want 200", c)
	}
	for _, c := range held {
		<-c
	}
	if c := <-open("flood"); c != http.StatusOK {
		t.Fatalf("after its streams closed: %d, want 200", c)
	}
}
