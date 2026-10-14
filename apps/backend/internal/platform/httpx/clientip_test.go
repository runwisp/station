package httpx

import (
	"net/http"
	"net/netip"
	"testing"
)

func ipReq(remoteAddr, xff, xrealip string) *http.Request {
	r, _ := http.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = remoteAddr
	if xff != "" {
		r.Header.Set("X-Forwarded-For", xff)
	}
	if xrealip != "" {
		r.Header.Set("X-Real-IP", xrealip)
	}
	return r
}

func TestRequestOrigin(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	fwd := func(remote string) *http.Request {
		r := ipReq(remote, "", "")
		r.Host = "10.0.0.2:8787"
		r.Header.Set("X-Forwarded-Proto", "https")
		r.Header.Set("X-Forwarded-Host", "station.example.com, inner")
		return r
	}
	if got := RequestOrigin(trusted, fwd("10.1.1.1:80")); got != "https://station.example.com" {
		t.Errorf("trusted proxy: got %q", got)
	}
	// A direct client can't redirect uploads by forging the headers.
	if got := RequestOrigin(trusted, fwd("203.0.113.7:9999")); got != "http://10.0.0.2:8787" {
		t.Errorf("untrusted peer: got %q", got)
	}
}

func TestUntrustedProxy(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	proto := ipReq("172.17.0.1:5000", "", "")
	proto.Header.Set("X-Forwarded-Proto", "https")
	for _, c := range []struct {
		name string
		r    *http.Request
		want string
	}{
		{"untrusted peer with XFF", ipReq("172.17.0.1:5000", "203.0.113.9", ""), "172.17.0.1"},
		{"untrusted peer with X-Forwarded-Proto", proto, "172.17.0.1"},
		{"trusted peer", ipReq("10.1.2.3:5000", "203.0.113.9", ""), ""},
		{"no forwarding headers", ipReq("172.17.0.1:5000", "", ""), ""},
	} {
		if got := UntrustedProxy(trusted, c.r); got != c.want {
			t.Errorf("%s: UntrustedProxy = %q, want %q", c.name, got, c.want)
		}
	}
}
