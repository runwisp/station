package httpx

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
)

type clientIPKey struct{}

// WithClientIP records the request's resolved client IP (see
// ClientIPResolver) in ctx.
func WithClientIP(ctx context.Context, ip string) context.Context {
	return context.WithValue(ctx, clientIPKey{}, ip)
}

// ClientIP reports what WithClientIP recorded; "" when absent.
func ClientIP(ctx context.Context) string {
	v, _ := ctx.Value(clientIPKey{}).(string)
	return v
}

// ClientIPResolver returns a func that resolves the real client IP of a
// request. Forwarding headers are attacker-controlled unless the direct peer
// is a proxy we operate, so X-Forwarded-For / X-Real-IP are honored ONLY when
// the peer address falls inside one of the trusted prefixes, otherwise a
// client could rotate a forged XFF per request and sidestep per-IP rate
// limits (and pollute session metadata). With a trusted peer the XFF chain is
// walked right-to-left and the first hop outside the trusted set wins; forged
// or garbage hops are skipped. An empty trusted set means headers are never
// honored and the transport peer always wins.
//
// The first request carrying forwarding headers from an untrusted peer logs a
// warning on logger (nil = silent): behind an unlisted proxy every client
// shares the proxy's address, and with it one login rate-limit bucket.
func ClientIPResolver(trusted []netip.Prefix, logger *slog.Logger) func(*http.Request) string {
	var warnOnce sync.Once
	inTrusted := func(a netip.Addr) bool { return inPrefixes(trusted, a) }
	return func(r *http.Request) string {
		peer := remoteHost(r)
		if !peerTrusted(trusted, r) {
			if logger != nil && (r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("X-Real-IP") != "") {
				warnOnce.Do(func() {
					logger.Warn("ignoring X-Forwarded-For from a peer outside RUNWISP_HTTP_TRUSTED_PROXIES; if a reverse proxy fronts the station, list it there or all clients share one rate-limit bucket", "peer", peer)
				})
			}
			return peer
		}
		if xf := r.Header.Get("X-Forwarded-For"); xf != "" {
			hops := strings.Split(xf, ",")
			for i := len(hops) - 1; i >= 0; i-- {
				a, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
				if err != nil {
					continue
				}
				if !inTrusted(a) {
					return a.Unmap().String()
				}
			}
		}
		if a, err := netip.ParseAddr(strings.TrimSpace(r.Header.Get("X-Real-IP"))); err == nil {
			return a.Unmap().String()
		}
		return peer
	}
}

// inPrefixes reports whether a falls inside one of prefixes.
func inPrefixes(prefixes []netip.Prefix, a netip.Addr) bool {
	a = a.Unmap()
	for _, p := range prefixes {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// peerTrusted reports whether r's direct transport peer is one of the trusted
// proxies, i.e. whether its forwarding headers may be believed.
func peerTrusted(trusted []netip.Prefix, r *http.Request) bool {
	addr, err := netip.ParseAddr(remoteHost(r))
	return err == nil && inPrefixes(trusted, addr)
}

// UntrustedProxy returns r's transport peer when r carries forwarding
// headers the station ignores because that peer isn't a trusted proxy; ""
// otherwise. Behind such a proxy every client shares its address and HTTPS
// requests look like plain HTTP.
func UntrustedProxy(trusted []netip.Prefix, r *http.Request) string {
	if peerTrusted(trusted, r) {
		return ""
	}
	for _, h := range []string{"X-Forwarded-For", "X-Real-IP", "X-Forwarded-Proto"} {
		if r.Header.Get(h) != "" {
			return remoteHost(r)
		}
	}
	return ""
}

// remoteHost strips the port off the transport remote address.
func remoteHost(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
