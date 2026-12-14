package httpx

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/platform/timex"
)

// hostRefresh is how long resolved proxy hostnames are trusted before a
// peer that matches none of them makes them resolve again. A proxy container
// that restarts can come back on another address.
const hostRefresh = 10 * time.Second

// lookupTimeout bounds one resolution, which runs on a request's path.
const lookupTimeout = 2 * time.Second

// TrustedProxies is RUNWISP_HTTP_TRUSTED_PROXIES: the fronting proxies whose
// forwarding headers are believed (see ClientIPResolver for why only theirs).
// Entries are IPs, CIDRs or hostnames. A hostname is for a proxy whose
// address isn't fixed, like a reverse proxy container on a compose network
// (172.x on Docker, 10.89.x on Podman): it is resolved when a peer matches
// nothing else, at most every hostRefresh, and a name that doesn't resolve
// trusts nothing. The resolved addresses live only in memory. A nil
// *TrustedProxies trusts nobody.
type TrustedProxies struct {
	prefixes []netip.Prefix
	hosts    []string
	clock    timex.Clock
	lookup   func(ctx context.Context, host string) ([]netip.Addr, error)

	mu         sync.Mutex
	addrs      []netip.Addr
	next       time.Time
	refreshing bool
}

// ParseTrustedProxies parses the list; a bare IP becomes a single-address
// prefix. An entry that is neither an IP, a CIDR nor a hostname fails, naming
// the entry, so a typo stops startup instead of silently mistrusting the
// ingress.
func ParseTrustedProxies(entries []string, clock timex.Clock) (*TrustedProxies, error) {
	t := &TrustedProxies{clock: clock, lookup: func(ctx context.Context, host string) ([]netip.Addr, error) {
		return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	}}
	for _, s := range entries {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if p, err := netip.ParsePrefix(s); err == nil {
			t.prefixes = append(t.prefixes, p)
			continue
		}
		if a, err := netip.ParseAddr(s); err == nil {
			t.prefixes = append(t.prefixes, netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen()))
			continue
		}
		if !validHostname(s) {
			return nil, fmt.Errorf("httpx: trusted proxy %q is not an IP, CIDR or hostname", s)
		}
		t.hosts = append(t.hosts, s)
	}
	return t, nil
}

// Contains reports whether a is one of the trusted proxies.
func (t *TrustedProxies) Contains(a netip.Addr) bool {
	if t == nil {
		return false
	}
	a = a.Unmap()
	if inPrefixes(t.prefixes, a) {
		return true
	}
	if len(t.hosts) == 0 {
		return false
	}
	t.mu.Lock()
	hit := slices.Contains(t.addrs, a)
	due := !hit && !t.refreshing && !t.clock.Now().Before(t.next)
	if due {
		// One request resolves; the others keep the addresses they have
		// rather than queue behind the lookup.
		t.refreshing = true
	}
	t.mu.Unlock()
	if !due {
		return hit
	}
	addrs := t.resolve()
	t.mu.Lock()
	t.addrs, t.next, t.refreshing = addrs, t.clock.Now().Add(hostRefresh), false
	t.mu.Unlock()
	return slices.Contains(addrs, a)
}

func (t *TrustedProxies) resolve() []netip.Addr {
	ctx, cancel := context.WithTimeout(context.Background(), lookupTimeout)
	defer cancel()
	var out []netip.Addr
	for _, h := range t.hosts {
		addrs, err := t.lookup(ctx, h)
		if err != nil {
			continue
		}
		for _, a := range addrs {
			out = append(out, a.Unmap())
		}
	}
	return out
}

// validHostname accepts DNS names: dot-separated labels of letters, digits,
// hyphens and underscores (compose service names may have them).
func validHostname(s string) bool {
	if len(s) > 253 {
		return false
	}
	for label := range strings.SplitSeq(strings.TrimSuffix(s, "."), ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		if strings.ContainsFunc(label, func(c rune) bool {
			return c != '-' && c != '_' && (c < '0' || c > '9') && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z')
		}) {
			return false
		}
	}
	return true
}
