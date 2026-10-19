package idempotency

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/platform/memstate"
)

func noSession(_ context.Context) (core.Session, bool) { return core.Session{}, false }
func withSession(_ context.Context) (core.Session, bool) {
	return core.Session{ID: "sess1", UserID: "user1"}, true
}

func TestMiddleware_passthrough_GET(t *testing.T) {
	calls := 0
	h := Middleware(memstate.NewIdempotencyStore(nil), withSession)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set(idempotencyKeyHeader, "key1")
	h.ServeHTTP(httptest.NewRecorder(), req)
	h.ServeHTTP(httptest.NewRecorder(), req)

	if calls != 2 {
		t.Errorf("calls = %d, want 2 (GET is never cached)", calls)
	}
}

func TestMiddleware_passthrough_noKey(t *testing.T) {
	calls := 0
	h := Middleware(memstate.NewIdempotencyStore(nil), withSession)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusCreated)
	}))

	req := httptest.NewRequest(http.MethodPost, "/", nil)
	h.ServeHTTP(httptest.NewRecorder(), req)
	h.ServeHTTP(httptest.NewRecorder(), req)

	if calls != 2 {
		t.Errorf("calls = %d, want 2 (no Idempotency-Key header)", calls)
	}
}

func TestMiddleware_passthrough_noSession(t *testing.T) {
	calls := 0
	h := Middleware(memstate.NewIdempotencyStore(nil), noSession)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusCreated)
	}))

	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.Header.Set(idempotencyKeyHeader, "k1")
	h.ServeHTTP(httptest.NewRecorder(), req)
	h.ServeHTTP(httptest.NewRecorder(), req)

	if calls != 2 {
		t.Errorf("calls = %d, want 2 (no session = no caching)", calls)
	}
}

func TestMiddleware_caches_on_second_call(t *testing.T) {
	calls := 0
	store := memstate.NewIdempotencyStore(nil)
	h := Middleware(store, withSession)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":"abc"}`))
	}))

	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.Header.Set(idempotencyKeyHeader, "key-xyz")

	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, req)

	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req)

	if calls != 1 {
		t.Errorf("handler calls = %d, want 1", calls)
	}
	if rec1.Code != rec2.Code {
		t.Errorf("status codes differ: %d vs %d", rec1.Code, rec2.Code)
	}
	if rec1.Body.String() != rec2.Body.String() {
		t.Errorf("bodies differ: %q vs %q", rec1.Body.String(), rec2.Body.String())
	}
}

// A 5xx must NOT be cached: the failure releases the reservation so the
// client's retry re-executes (and can succeed) instead of replaying the
// failure for 24 hours.
func TestMiddleware_5xx_releases_and_retries(t *testing.T) {
	calls := 0
	store := memstate.NewIdempotencyStore(nil)
	h := Middleware(store, withSession)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":"abc"}`))
	}))

	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.Header.Set(idempotencyKeyHeader, "key-5xx")

	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, req)
	if rec1.Code != http.StatusBadGateway {
		t.Fatalf("first call = %d, want 502", rec1.Code)
	}

	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req)
	if calls != 2 {
		t.Errorf("handler calls = %d, want 2 (5xx must not be cached)", calls)
	}
	if rec2.Code != http.StatusCreated {
		t.Errorf("retry = %d, want 201", rec2.Code)
	}

	// And the success IS now cached.
	rec3 := httptest.NewRecorder()
	h.ServeHTTP(rec3, req)
	if calls != 2 {
		t.Errorf("handler calls = %d after third request, want still 2", calls)
	}
}

// 4xx outcomes are deterministic and ARE cached - retrying a validation
// failure with the same key must not re-execute the handler.
func TestMiddleware_4xx_is_cached(t *testing.T) {
	calls := 0
	h := Middleware(memstate.NewIdempotencyStore(nil), withSession)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusUnprocessableEntity)
	}))

	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.Header.Set(idempotencyKeyHeader, "key-4xx")
	h.ServeHTTP(httptest.NewRecorder(), req)
	h.ServeHTTP(httptest.NewRecorder(), req)

	if calls != 1 {
		t.Errorf("handler calls = %d, want 1 (4xx is cached)", calls)
	}
}

// A concurrent duplicate (reservation held, no response yet) must get 409 -
// not execute the handler a second time in parallel.
func TestMiddleware_inflight_conflicts(t *testing.T) {
	calls := 0
	store := memstate.NewIdempotencyStore(nil)
	h := Middleware(store, withSession)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusCreated)
	}))

	// Simulate the first request being mid-flight: reservation exists.
	if _, state, _ := store.Begin(context.Background(), "sess1", "key-conc"); state != memstate.BeginProceed {
		t.Fatalf("seed reservation: state = %v", state)
	}

	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.Header.Set(idempotencyKeyHeader, "key-conc")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if calls != 0 {
		t.Errorf("handler ran %d times during in-flight duplicate, want 0", calls)
	}
	if rec.Code != http.StatusConflict {
		t.Errorf("in-flight duplicate = %d, want 409", rec.Code)
	}
}

// A handler panic must release the reservation (the deferred Finish), so the
// retry executes instead of 409ing until the in-flight TTL.
func TestMiddleware_panic_releases(t *testing.T) {
	calls := 0
	store := memstate.NewIdempotencyStore(nil)
	h := Middleware(store, withSession)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			panic("boom")
		}
		w.WriteHeader(http.StatusCreated)
	}))

	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.Header.Set(idempotencyKeyHeader, "key-panic")

	func() {
		defer func() { _ = recover() }()
		h.ServeHTTP(httptest.NewRecorder(), req)
	}()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if calls != 2 || rec.Code != http.StatusCreated {
		t.Errorf("retry after panic: calls=%d code=%d, want 2/201", calls, rec.Code)
	}
}

// Reusing a key against a different endpoint must 422, never replay the
// other endpoint's response.
func TestMiddleware_fingerprint_mismatch(t *testing.T) {
	store := memstate.NewIdempotencyStore(nil)
	h := Middleware(store, withSession)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":"abc"}`))
	}))

	req1 := httptest.NewRequest(http.MethodPost, "/tasks", nil)
	req1.Header.Set(idempotencyKeyHeader, "key-fp")
	h.ServeHTTP(httptest.NewRecorder(), req1)

	req2 := httptest.NewRequest(http.MethodPost, "/runners", nil)
	req2.Header.Set(idempotencyKeyHeader, "key-fp")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req2)

	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("cross-endpoint replay = %d, want 422", rec.Code)
	}
	if rec.Body.String() == `{"id":"abc"}` {
		t.Error("replayed the other endpoint's body on fingerprint mismatch")
	}
}

// The same key with a different body is a different request (422), and the
// handler still reads the body it was sent.
func TestMiddleware_body_is_fingerprinted(t *testing.T) {
	var got []string
	h := Middleware(memstate.NewIdempotencyStore(nil), withSession)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, string(b))
		w.WriteHeader(http.StatusCreated)
	}))
	post := func(body string) int {
		req := httptest.NewRequest(http.MethodPost, "/tasks", strings.NewReader(body))
		req.Header.Set(idempotencyKeyHeader, "key-body")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	if code := post(`{"name":"a"}`); code != http.StatusCreated {
		t.Fatalf("first = %d", code)
	}
	if code := post(`{"name":"a"}`); code != http.StatusCreated || len(got) != 1 {
		t.Fatalf("same body: code=%d calls=%d, want a 201 replay", code, len(got))
	}
	if code := post(`{"name":"b"}`); code != http.StatusUnprocessableEntity {
		t.Fatalf("other body = %d, want 422", code)
	}
	if got[0] != `{"name":"a"}` {
		t.Fatalf("handler read %q", got[0])
	}
}

// Another session of the same user never gets this session's response.
func TestMiddleware_scoped_to_session(t *testing.T) {
	calls := 0
	store := memstate.NewIdempotencyStore(nil)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusCreated)
	})
	for _, id := range []string{"sess1", "sess2"} {
		sess := func(context.Context) (core.Session, bool) { return core.Session{ID: id, UserID: "user1"}, true }
		req := httptest.NewRequest(http.MethodPost, "/tasks", nil)
		req.Header.Set(idempotencyKeyHeader, "shared")
		Middleware(store, sess)(handler).ServeHTTP(httptest.NewRecorder(), req)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2 (one per session)", calls)
	}
}
