// Package licensing implements the Station license: a key that unlocks the
// licensed features and says how many machines it is sized for, and a meter
// of connected daemons. Machines and people are never limited.
//
// A key (rwlic_…) is leased: the license server leases it to one installation
// at a time, and the lease is renewed daily. Without a key nothing contacts
// the server.
package licensing

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Kinds a lease can carry. Community is the keyless default.
const (
	KindCommunity     = "community"
	KindPro           = "pro"
	KindTrial         = "trial"
	KindNonCommercial = "noncommercial"
	KindEnterprise    = "enterprise"
	// KindPioneer is the key given to people who shaped the daemon before
	// Station shipped: unlimited and without a real end date.
	KindPioneer = "pioneer"
	// KindEarlyAccess is the free Early Access key. Only leases carry it:
	// the license server grants it to official Early Access releases for a
	// while after each
	// ships.
	KindEarlyAccess = "early_access"
)

// leaseKey verifies leases. The private half never leaves the license server.
// A var, not a const, so tests can sign their own.
var leaseKey = mustPublicKey("9Qx9Hv8jmxyrjDOrPg8CbuCWYVAYQSPtyrG+M+9/E64=")

func mustPublicKey(b64 string) ed25519.PublicKey {
	b, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(b) != ed25519.PublicKeySize {
		panic("licensing: bad built-in public key")
	}
	return b
}

// Key is a lease's signed payload.
type Key struct {
	Licensee string `json:"licensee"`
	// Machines is how many machines the license is sized for; 0 means
	// unlimited. Going over it only shows a notice.
	Machines int       `json:"machines"`
	Expires  time.Time `json:"expires"`
	Kind     string    `json:"kind"`

	// Installation is the installation the lease was granted to, LeaseUntil
	// when it runs out unless renewed, and EarlyAccessUntil when an Early Access key stops
	// working on this release.
	Installation     string     `json:"installation,omitempty"`
	LeaseUntil       time.Time  `json:"leaseUntil,omitzero"`
	EarlyAccessUntil *time.Time `json:"earlyAccessUntil,omitempty"`
}

// community is the key an installation runs on without a license in force.
var community = Key{Kind: KindCommunity}

// isKey reports whether key looks like a license key.
func isKey(key string) bool { return strings.HasPrefix(key, "rwlic_") }

// ParseLease verifies and decodes a lease from the license server:
// base64url(payload JSON) "." base64url(ed25519 signature over the payload
// bytes). Expiry is not checked here; see Key.Expired.
func ParseLease(s string) (Key, error) {
	payloadB64, sigB64, ok := strings.Cut(strings.TrimSpace(s), ".")
	if !ok {
		return Key{}, errors.New("not a lease")
	}
	payload, err := base64.RawURLEncoding.DecodeString(payloadB64)
	if err != nil {
		return Key{}, errors.New("not a lease")
	}
	sig, err := base64.RawURLEncoding.DecodeString(sigB64)
	if err != nil || !ed25519.Verify(leaseKey, payload, sig) {
		return Key{}, errors.New("signature does not match")
	}
	var k Key
	if err := json.Unmarshal(payload, &k); err != nil {
		return Key{}, fmt.Errorf("bad payload: %w", err)
	}
	if k.Machines < 0 || k.Expires.IsZero() {
		return Key{}, errors.New("bad payload: machines or expires invalid")
	}
	switch k.Kind {
	case KindPro, KindTrial, KindNonCommercial, KindEnterprise, KindEarlyAccess, KindPioneer:
	default:
		return Key{}, fmt.Errorf("unknown kind %q", k.Kind)
	}
	if k.Installation == "" || k.LeaseUntil.IsZero() {
		return Key{}, errors.New("bad lease: installation or leaseUntil missing")
	}
	return k, nil
}

// Expired reports whether the key or its lease has run out at now. Community
// never does.
func (k Key) Expired(now time.Time) bool {
	if k.Kind == KindCommunity {
		return false
	}
	return !now.Before(k.Expires) || (!k.LeaseUntil.IsZero() && !now.Before(k.LeaseUntil))
}
