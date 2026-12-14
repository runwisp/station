package httpx

import (
	"net/http"
	"testing"

	"github.com/runwisp/station-backend/internal/platform/timex"
)

func mustTrusted(t *testing.T, entries ...string) *TrustedProxies {
	t.Helper()
	tp, err := ParseTrustedProxies(entries, timex.NewFake())
	if err != nil {
		t.Fatal(err)
	}
	return tp
}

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

func TestClientIPResolver(t *testing.T) {
	trusted := mustTrusted(t, "10.0.0.0/8")
	cases := []struct {
		name    string
		trusted *TrustedProxies
		req     *http.Request
		want    string
	}{
		// The attack the resolver exists for: a direct client forging
		// forwarding headers must still be keyed by its transport IP.
		{"untrusted peer ignores forged XFF", trusted,
			ipReq("203.0.113.7:9999", "1.2.3.4", "5.6.7.8"), "203.0.113.7"},
		{"nil trusted set ignores headers", nil,
			ipReq("203.0.113.7:9999", "1.2.3.4", ""), "203.0.113.7"},
		{"trusted peer takes rightmost untrusted hop", trusted,
			ipReq("10.1.1.1:80", "198.51.100.9, 10.2.2.2", ""), "198.51.100.9"},
		{"client-forged prefix hops are unreachable", trusted,
			ipReq("10.1.1.1:80", "6.6.6.6, 198.51.100.9", ""), "198.51.100.9"},
		{"garbage hops are skipped", trusted,
			ipReq("10.1.1.1:80", "198.51.100.9, not-an-ip", ""), "198.51.100.9"},
		{"all-trusted chain falls back to X-Real-IP", trusted,
			ipReq("10.1.1.1:80", "10.3.3.3", "198.51.100.9"), "198.51.100.9"},
		{"all-trusted chain without X-Real-IP keeps peer", trusted,
			ipReq("10.1.1.1:80", "10.3.3.3", ""), "10.1.1.1"},
		{"v4-mapped v6 hop normalizes", trusted,
			ipReq("10.1.1.1:80", "::ffff:198.51.100.9", ""), "198.51.100.9"},
		{"portless remote addr survives", trusted,
			ipReq("203.0.113.7", "1.2.3.4", ""), "203.0.113.7"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ClientIPResolver(tc.trusted, nil)(tc.req); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRequestOrigin(t *testing.T) {
	trusted := mustTrusted(t, "10.0.0.0/8")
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
	trusted := mustTrusted(t, "10.0.0.0/8")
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
