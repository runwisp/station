// Package runnertoken mints runner tokens: rwrun_ and the packed org and
// secret (orgtoken; domain.RunnerTokenPrefix has the format).
// The daemon never sends its token: it authenticates with the token key
// (runnerpsk.TokenKey), which Mint returns for the station to store.
package runnertoken

import (
	"fmt"

	"github.com/runwisp/station-backend/internal/auth/orgtoken"
	"github.com/runwisp/station-backend/internal/auth/runnerpsk"
	"github.com/runwisp/station-backend/internal/domain"
)

// Mint generates a fresh runner token. Returns the plaintext token (only ever
// returned once, by the create handler), its hash (runner_tokens.hash, the
// public id the daemon names in auth:init), its token key (stored sealed) and
// the "...xxxxxx" hint shown in the UI. The runner isn't in the token: the
// station finds it from the hash.
func Mint(orgID string) (token, hash string, key []byte, hint string, err error) {
	packed, err := orgtoken.New(orgID, domain.RunnerTokenSecretBytes)
	if err != nil {
		return "", "", nil, "", fmt.Errorf("runnertoken: %w", err)
	}
	token = domain.RunnerTokenPrefix + packed
	return token, runnerpsk.TokenHash(token), runnerpsk.TokenKey(token), "..." + token[len(token)-6:], nil
}
