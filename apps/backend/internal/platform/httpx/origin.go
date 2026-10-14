package httpx

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// IsHTTPS reports whether the client reached the station over HTTPS: the
// connection itself is TLS, or a trusted proxy (see ClientIPResolver for why
// only trusted ones) says so in X-Forwarded-Proto. A direct client can't fake
// it, so a plain-HTTP request never gets treated as encrypted.
func IsHTTPS(trusted []netip.Prefix, r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	return peerTrusted(trusted, r) && strings.EqualFold(firstHeaderValue(r, "X-Forwarded-Proto"), "https")
}

// RequestOrigin returns the scheme://host the client dialled to reach the
// station. Behind a trusted proxy that is X-Forwarded-Proto and
// X-Forwarded-Host (each falling back to the request's own TLS state and Host);
// from any other peer the forwarding headers are ignored.
func RequestOrigin(trusted []netip.Prefix, r *http.Request) string {
	scheme := "http"
	if IsHTTPS(trusted, r) {
		scheme = "https"
	}
	host := r.Host
	if peerTrusted(trusted, r) {
		if fh := firstHeaderValue(r, "X-Forwarded-Host"); fh != "" {
			host = fh
		}
	}
	return scheme + "://" + host
}

// firstHeaderValue is the first comma-separated element of header name: a
// chain of proxies appends, and the first entry is what the client sent to
// the outermost one.
func firstHeaderValue(r *http.Request, name string) string {
	v, _, _ := strings.Cut(r.Header.Get(name), ",")
	return strings.TrimSpace(v)
}

// DisplayURL turns a bind address (e.g. ":8787", "0.0.0.0:8787") into the
// operator-reachable URL for the startup banner. The station never serves TLS
// itself, so the scheme is always http. Wildcard binds aren't themselves
// connectable, so they're mapped to localhost.
func DisplayURL(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "http://" + addr
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "localhost"
	}
	return fmt.Sprintf("http://%s:%s", host, port)
}
