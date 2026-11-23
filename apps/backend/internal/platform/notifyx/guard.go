package notifyx

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"syscall"
)

// maxRedirects caps how many redirects a channel POST may follow.
const maxRedirects = 3

// errPrivateAddr is returned when a notifier targets a non-public address.
var errPrivateAddr = errors.New("notifyx: destination is not a public address (set RUNWISP_NOTIFY_ALLOW_PRIVATE=true to allow)")

// blockedPrefixes are non-public ranges the netip predicates in publicOnly
// don't cover.
var blockedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),     // "this network", reaches the host on Linux
	netip.MustParsePrefix("100.64.0.0/10"), // carrier-grade NAT
	netip.MustParsePrefix("198.18.0.0/15"), // benchmarking
	netip.MustParsePrefix("240.0.0.0/4"),   // reserved ("class E")
	netip.MustParsePrefix("fec0::/10"),     // site-local (deprecated, still routed on some networks)
	netip.MustParsePrefix("::/96"),         // IPv4-compatible (deprecated): embeds an IPv4 target
	netip.MustParsePrefix("2001::/32"),     // Teredo: tunnels to an obfuscated IPv4 target
}

// NAT64 and 6to4 addresses stand for an IPv4 target. They stay reachable (an
// IPv6-only host with DNS64 reaches every IPv4-only webhook this way) but are
// held to the same check as the IPv4 address they embed.
var (
	nat64WellKnown = netip.MustParsePrefix("64:ff9b::/96")
	nat64LocalUse  = netip.MustParsePrefix("64:ff9b:1::/48")
	sixToFour      = netip.MustParsePrefix("2002::/16")
)

// publicOnly is a net.Dialer Control hook that refuses to connect to
// loopback, private, link-local (instance metadata) and other non-public
// addresses. It runs on the resolved IP at connect time, so DNS rebinding and
// redirects to an internal host are caught too.
func publicOnly(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return err
	}
	// The refusal names no address: it reaches the org admin who saved the
	// channel, and the resolved IP would map the station's internal DNS.
	ip = ip.Unmap()
	if !isPublic(ip) {
		return errPrivateAddr
	}
	if v4, ok := embeddedIPv4(ip); ok && !isPublic(v4) {
		return errPrivateAddr
	}
	return nil
}

func isPublic(ip netip.Addr) bool {
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return false
	}
	for _, p := range blockedPrefixes {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

// embeddedIPv4 returns the IPv4 target of a NAT64 or 6to4 address.
// ponytail: the local-use NAT64 prefix is read with the /96 layout (IPv4 in
// the last 32 bits), the common deployment; a shorter RFC 6052 prefix length
// would need its own bit layout.
func embeddedIPv4(ip netip.Addr) (netip.Addr, bool) {
	b := ip.As16()
	switch {
	case nat64WellKnown.Contains(ip), nat64LocalUse.Contains(ip):
		return netip.AddrFrom4([4]byte(b[12:16])), true
	case sixToFour.Contains(ip):
		return netip.AddrFrom4([4]byte(b[2:6])), true
	}
	return netip.Addr{}, false
}

// newDialer returns the dialer every outbound channel connection uses.
func newDialer(allowPrivate bool) *net.Dialer {
	d := &net.Dialer{Timeout: httpTimeout}
	if !allowPrivate {
		d.Control = publicOnly
	}
	return d
}

// newHTTPClient builds the channel HTTP client: bounded, redirect-capped, and
// dialing through newDialer.
func newHTTPClient(allowPrivate bool) *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.DialContext = newDialer(allowPrivate).DialContext
	// While the guard is on, HTTP_PROXY/HTTPS_PROXY are ignored: the proxy
	// would make the connection on our behalf, so the guard would only see the
	// proxy and an org admin could tunnel a webhook to an internal address.
	// With private destinations allowed there is nothing to bypass, and an
	// egress proxy keeps working.
	if !allowPrivate {
		tr.Proxy = nil
	}
	return &http.Client{
		Timeout:   httpTimeout,
		Transport: tr,
		CheckRedirect: func(_ *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return fmt.Errorf("notifyx: stopped after %d redirects", maxRedirects)
			}
			return nil
		},
	}
}

// PublicHost reports whether a URL host (port optional) may be a public
// destination: false for "localhost" and for literal non-public IPs. A DNS
// name passes; it is resolved only at send time, where publicOnly is the real
// check. Used to reject an obviously internal target when a channel is saved.
func PublicHost(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.Trim(host, "[]"), ".")
	if strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".localhost") {
		return false
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return true
	}
	ip = ip.Unmap()
	if !isPublic(ip) {
		return false
	}
	if v4, ok := embeddedIPv4(ip); ok && !isPublic(v4) {
		return false
	}
	return true
}
