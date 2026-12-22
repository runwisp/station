package httpx

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// fakeLimiter is a scripted RateLimiter: it records each call and returns the
// canned (allowed, retryAfter, err) for the next invocation.
type fakeLimiter struct {
	allowed    bool
	retryAfter time.Duration
	err        error
	calls      int
	lastBucket string
	lastIP     string
}

func (f *fakeLimiter) Allow(_ context.Context, ip, bucket string, _ int, _ time.Duration) (bool, time.Duration, error) {
	f.calls++
	f.lastIP, f.lastBucket = ip, bucket
	return f.allowed, f.retryAfter, f.err
}

func ipFromHeader(r *http.Request) string { return r.Header.Get("X-Test-IP") }

var loginRule = []RateLimitRule{{Path: "/api/v1/auth/login", Bucket: "login", Limit: 5, Window: time.Minute}}

func serve(mw func(http.Handler) http.Handler, path string) (*httptest.ResponseRecorder, *int) {
	served := 0
	h := mw(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		served++
		w.WriteHeader(http.StatusOK)
	}))
	req := httptest.NewRequest(http.MethodPost, path, nil)
	req.Header.Set("X-Test-IP", "9.9.9.9")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec, &served
}

func TestRateLimitAllowsUnderLimit(t *testing.T) {
	f := &fakeLimiter{allowed: true}
	rec, served := serve(RateLimitByPath(f, ipFromHeader, loginRule, nil), "/api/v1/auth/login")
	if rec.Code != http.StatusOK || *served != 1 {
		t.Fatalf("code=%d served=%d want 200/1", rec.Code, *served)
	}
	if f.lastBucket != "login" || f.lastIP != "9.9.9.9" {
		t.Errorf("limiter saw bucket=%q ip=%q", f.lastBucket, f.lastIP)
	}
}

func TestRateLimitDeniesOverLimitWithRetryAfter(t *testing.T) {
	f := &fakeLimiter{allowed: false, retryAfter: 42 * time.Second}
	rec, served := serve(RateLimitByPath(f, ipFromHeader, loginRule, nil), "/api/v1/auth/login")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("code=%d want 429", rec.Code)
	}
	if *served != 0 {
		t.Error("handler ran on a denied request")
	}
	if got := rec.Header().Get("Retry-After"); got != "42" {
		t.Errorf("Retry-After=%q want 42", got)
	}
}

func TestRateLimitRetryAfterFloorsToOne(t *testing.T) {
	f := &fakeLimiter{allowed: false, retryAfter: 200 * time.Millisecond}
	rec, _ := serve(RateLimitByPath(f, ipFromHeader, loginRule, nil), "/api/v1/auth/login")
	if got := rec.Header().Get("Retry-After"); got != "1" {
		t.Errorf("Retry-After=%q want 1 (floored)", got)
	}
}

func TestRateLimitFailsOpenOnError(t *testing.T) {
	f := &fakeLimiter{allowed: false, err: errors.New("limiter down")}
	rec, served := serve(RateLimitByPath(f, ipFromHeader, loginRule, nil), "/api/v1/auth/login")
	if rec.Code != http.StatusOK || *served != 1 {
		t.Fatalf("code=%d served=%d want 200/1 (fail-open)", rec.Code, *served)
	}
}

func TestRateLimitUnmatchedPathPassesThrough(t *testing.T) {
	f := &fakeLimiter{allowed: false} // would deny if consulted
	rec, served := serve(RateLimitByPath(f, ipFromHeader, loginRule, nil), "/api/v1/me")
	if rec.Code != http.StatusOK || *served != 1 {
		t.Fatalf("code=%d served=%d want 200/1", rec.Code, *served)
	}
	if f.calls != 0 {
		t.Errorf("limiter consulted on unmatched path (%d calls)", f.calls)
	}
}

// One IPv6 host holds a whole /64; rotating addresses inside it must not buy
// fresh rate-limit buckets.
func TestRateLimitKeysIPv6ByPrefix(t *testing.T) {
	for ip, want := range map[string]string{
		"2001:db8:1:2:aaaa::1": "2001:db8:1:2::/64",
		"2001:db8:1:2:bbbb::9": "2001:db8:1:2::/64",
		"203.0.113.7":          "203.0.113.7",
		"::ffff:203.0.113.7":   "::ffff:203.0.113.7",
		"not-an-ip":            "not-an-ip",
		"fe80::1%eth0":         "fe80::/64",
	} {
		if got := RateLimitKey(ip); got != want {
			t.Errorf("RateLimitKey(%q) = %q, want %q", ip, got, want)
		}
	}
}
