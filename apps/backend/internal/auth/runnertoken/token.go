// Package runnertoken mints runner tokens (rwrun_<orgId>.<runnerId>.<secret>).
// The daemon never sends its token: it authenticates with the token key
// (runnerpsk.TokenKey), which Mint returns for the station to store.
package runnertoken

import (
	"crypto/rand"
	"fmt"
	"math/big"

	"github.com/runwisp/station-backend/internal/auth/runnerpsk"
	"github.com/runwisp/station-backend/internal/domain"
)

// Mint generates a fresh runner token. Returns the plaintext token (only ever
// returned once, by the create handler), its hash (runner_tokens.hash, the
// public id the daemon names in auth:init), its token key (stored sealed) and
// the "...xxxxxx" hint shown in the UI.
func Mint(orgID, runnerID string) (token, hash string, key []byte, hint string, err error) {
	secret := make([]byte, domain.RunnerTokenSecretBytes)
	if _, err := rand.Read(secret); err != nil {
		return "", "", nil, "", fmt.Errorf("runnertoken: read random secret: %w", err)
	}
	token = domain.RunnerTokenPrefix + orgID + "." + runnerID + "." + new(big.Int).SetBytes(secret).Text(62)
	return token, runnerpsk.TokenHash(token), runnerpsk.TokenKey(token), "..." + token[len(token)-6:], nil
}
