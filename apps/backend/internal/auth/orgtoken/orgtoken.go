// Package orgtoken packs an org id and a random secret into one base62
// number, N = org * 2^(8*secretBytes) + secret, so a token names its org
// without showing it. Runner tokens and ping keys use it.
package orgtoken

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"strings"
)

// orgAlphabet is every character an org id (a slug) can hold. An org is
// packed as base-38 digits, each 1 + the character's index here, so no digit
// is 0 and the org reads back until the number runs out.
const orgAlphabet = "-0123456789abcdefghijklmnopqrstuvwxyz"

var base = big.NewInt(int64(len(orgAlphabet) + 1))

// New packs orgID with secretBytes fresh random bytes. The format is part of
// the daemon protocol (domain.RunnerTokenPrefix).
func New(orgID string, secretBytes int) (string, error) {
	if orgID == "" {
		return "", fmt.Errorf("orgtoken: empty org id")
	}
	n := new(big.Int)
	for i := len(orgID) - 1; i >= 0; i-- {
		d := strings.IndexByte(orgAlphabet, orgID[i])
		if d < 0 {
			return "", fmt.Errorf("orgtoken: org id %q has %q, not in a slug", orgID, orgID[i])
		}
		n.Mul(n, base).Add(n, big.NewInt(int64(d+1)))
	}
	secret := make([]byte, secretBytes)
	if _, err := rand.Read(secret); err != nil {
		return "", fmt.Errorf("orgtoken: read random secret: %w", err)
	}
	// The secret takes the low bits, so the last characters differ between
	// tokens of one org.
	n.Lsh(n, uint(8*secretBytes)).Or(n, new(big.Int).SetBytes(secret))
	return n.Text(62), nil
}

// Org reads the org back from what New returned, "" when it is malformed.
// The caller bounds the length.
func Org(packed string, secretBytes int) string {
	n, ok := new(big.Int).SetString(packed, 62)
	// Only the form New writes: no sign, no leading zeros.
	if !ok || n.Sign() <= 0 || n.Text(62) != packed {
		return ""
	}
	n.Rsh(n, uint(8*secretBytes))
	var b strings.Builder
	for d := new(big.Int); n.Sign() > 0; {
		n.DivMod(n, base, d)
		if d.Sign() == 0 {
			return ""
		}
		b.WriteByte(orgAlphabet[d.Int64()-1])
	}
	return b.String()
}
