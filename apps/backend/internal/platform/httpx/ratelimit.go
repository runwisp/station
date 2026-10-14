package httpx

import (
	"context"
	"log/slog"
	"net/http"
	"net/netip"
	"strconv"
	"time"
)

// RateLimiter is the slice of the rate-limit store this middleware needs. Kept
// as an interface so httpx stays free of any concrete store implementation; the
// rate-limit store satisfies it.
type RateLimiter interface {
	Allow(ctx context.Context, ip, bucket string, limit int, window time.Duration) (allowed bool, retryAfter time.Duration, err error)
}

// RateLimitRule binds an exact request path to a fixed-window budget. Method
// is ignored (the rate-limited routes each have one method).
type RateLimitRule struct {
	Path   string
	Bucket string
	Limit  int
	Window time.Duration
}

// RateLimitByPath returns one middleware that applies per-path fixed-window
// limits: a request whose exact path matches a rule is counted against that
// rule's bucket; unmatched paths pass straight through. This lets the router
// wire a single middleware covering only the unauthenticated routes worth
// protecting, without per-route Group plumbing.
//
// It FAILS OPEN: any error talking to the store is logged and the request is
// allowed: availability beats enforcement for a control plane. On deny it
// writes 429 with a Retry-After header.
func RateLimitByPath(store RateLimiter, keyFn func(*http.Request) string, rules []RateLimitRule, logger *slog.Logger) func(http.Handler) http.Handler {
	byPath := make(map[string]RateLimitRule, len(rules))
	for _, rule := range rules {
		byPath[rule.Path] = rule
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rule, ok := byPath[r.URL.Path]
			if !ok {
				next.ServeHTTP(w, r)
				return
			}
			allowed, retryAfter, err := store.Allow(r.Context(), rateLimitKey(keyFn(r)), rule.Bucket, rule.Limit, rule.Window)
			if err != nil {
				if logger != nil {
					logger.Warn("rate-limit check failed; allowing", "bucket", rule.Bucket, "err", err)
				}
				next.ServeHTTP(w, r)
				return
			}
			if !allowed {
				secs := int(retryAfter.Round(time.Second).Seconds())
				if secs < 1 {
					secs = 1
				}
				w.Header().Set("Retry-After", strconv.Itoa(secs))
				http.Error(w, "rate limit exceeded", http.StatusTooManyRequests)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// rateLimitKey buckets a client address for rate limiting: an IPv4 address as
// is, an IPv6 address by its /64. A single IPv6 host usually holds a whole /64
// (SLAAC, privacy addresses), so keying by the full address would let one
// client rotate through 2^64 fresh buckets. Anything unparseable passes
// through unchanged.
func rateLimitKey(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil || a.Unmap().Is4() {
		return ip
	}
	p, err := a.WithZone("").Prefix(64)
	if err != nil {
		return ip
	}
	return p.String()
}
