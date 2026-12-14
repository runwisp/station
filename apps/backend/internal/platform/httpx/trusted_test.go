package httpx

import (
	"context"
	"errors"
	"net/netip"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/platform/timex"
)

func TestParseTrustedProxies(t *testing.T) {
	tp, err := ParseTrustedProxies([]string{"10.0.0.0/8", " 192.0.2.1 ", "", "fd00::1", "caddy", "proxy.internal"}, timex.NewFake())
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	want := []string{"10.0.0.0/8", "192.0.2.1/32", "fd00::1/128"}
	if len(tp.prefixes) != len(want) {
		t.Fatalf("got prefixes %v, want %v", tp.prefixes, want)
	}
	for i, p := range tp.prefixes {
		if p.String() != want[i] {
			t.Errorf("prefix[%d]=%s want %s", i, p, want[i])
		}
	}
	if len(tp.hosts) != 2 || tp.hosts[0] != "caddy" || tp.hosts[1] != "proxy.internal" {
		t.Errorf("hosts = %v", tp.hosts)
	}
	for _, junk := range []string{"10.0.0.0/33", "not a host", "-caddy", "a..b", "http://caddy"} {
		if _, err := ParseTrustedProxies([]string{junk}, timex.NewFake()); err == nil {
			t.Errorf("%q must error, not silently mistrust the ingress", junk)
		}
	}
}

func TestTrustedProxiesNilTrustsNobody(t *testing.T) {
	var tp *TrustedProxies
	if tp.Contains(netip.MustParseAddr("127.0.0.1")) {
		t.Fatal("nil set trusted a peer")
	}
}

func TestTrustedProxiesHostname(t *testing.T) {
	clock := timex.NewFake()
	tp, err := ParseTrustedProxies([]string{"caddy"}, clock)
	if err != nil {
		t.Fatal(err)
	}
	caddy := netip.MustParseAddr("10.89.1.5")
	resolved := []netip.Addr{}
	var lookupErr error
	lookups := 0
	tp.lookup = func(context.Context, string) ([]netip.Addr, error) {
		lookups++
		return resolved, lookupErr
	}

	// Profile off: the name doesn't resolve and nothing is trusted.
	lookupErr = errors.New("no such host")
	if tp.Contains(caddy) || lookups != 1 {
		t.Fatalf("unresolvable name: trusted, or lookups=%d", lookups)
	}
	// Within the refresh window a miss doesn't resolve again.
	lookupErr, resolved = nil, []netip.Addr{caddy}
	if tp.Contains(caddy) || lookups != 1 {
		t.Fatalf("lookup inside the refresh window: lookups=%d", lookups)
	}
	// After it, the proxy that has appeared is trusted, and hits are free.
	clock.Advance(hostRefresh)
	if !tp.Contains(caddy) || !tp.Contains(netip.MustParseAddr("::ffff:10.89.1.5")) || lookups != 2 {
		t.Fatalf("resolved proxy not trusted, lookups=%d", lookups)
	}
	if tp.Contains(netip.MustParseAddr("203.0.113.7")) || lookups != 2 {
		t.Fatalf("other peer trusted, or resolved again early: lookups=%d", lookups)
	}
	// The proxy came back elsewhere: the old address stops counting.
	clock.Advance(hostRefresh + time.Second)
	resolved = []netip.Addr{netip.MustParseAddr("10.89.1.9")}
	if tp.Contains(netip.MustParseAddr("203.0.113.7")) || tp.Contains(caddy) {
		t.Fatal("stale address still trusted")
	}
	if !tp.Contains(netip.MustParseAddr("10.89.1.9")) {
		t.Fatal("new address not trusted")
	}
}
