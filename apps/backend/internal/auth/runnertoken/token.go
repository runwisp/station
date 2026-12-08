// Package runnertoken mints runner tokens: rwrun_ and the base62 of
// N = org * 2^256 + secret (domain.RunnerTokenPrefix has the format).
// The daemon never sends its token: it authenticates with the token key
// (runnerpsk.TokenKey), which Mint returns for the station to store.
package runnertoken

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"strings"

	"github.com/runwisp/station-backend/internal/auth/runnerpsk"
	"github.com/runwisp/station-backend/internal/domain"
)

// orgAlphabet is every character an org id (a slug) can hold. An org is
// packed as base-38 digits, each 1 + the character's index here, so no digit
// is 0 and the daemon reads the org back until the number runs out.
const orgAlphabet = "-0123456789abcdefghijklmnopqrstuvwxyz"

// Mint generates a fresh runner token. Returns the plaintext token (only ever
// returned once, by the create handler), its hash (runner_tokens.hash, the
// public id the daemon names in auth:init), its token key (stored sealed) and
// the "...xxxxxx" hint shown in the UI. The runner isn't in the token: the
// station finds it from the hash.
func Mint(orgID string) (token, hash string, key []byte, hint string, err error) {
	if orgID == "" {
		return "", "", nil, "", fmt.Errorf("runnertoken: empty org id")
	}
	n, base := new(big.Int), big.NewInt(int64(len(orgAlphabet)+1))
	for i := len(orgID) - 1; i >= 0; i-- {
		d := strings.IndexByte(orgAlphabet, orgID[i])
		if d < 0 {
			return "", "", nil, "", fmt.Errorf("runnertoken: org id %q has %q, not in a slug", orgID, orgID[i])
		}
		n.Mul(n, base).Add(n, big.NewInt(int64(d+1)))
	}
	secret := make([]byte, domain.RunnerTokenSecretBytes)
	if _, err := rand.Read(secret); err != nil {
		return "", "", nil, "", fmt.Errorf("runnertoken: read random secret: %w", err)
	}
	// The secret takes the low bits, so the hint's last characters differ
	// between tokens of one org.
	n.Lsh(n, 8*domain.RunnerTokenSecretBytes).Or(n, new(big.Int).SetBytes(secret))
	token = domain.RunnerTokenPrefix + n.Text(62)
	return token, runnerpsk.TokenHash(token), runnerpsk.TokenKey(token), "..." + token[len(token)-6:], nil
}
