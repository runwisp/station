// Package apikey mints and hashes org API tokens ("rwapi_" + 32 random bytes,
// hex). Hashing and Authorization-header parsing reuse the runnertoken codec
// so both token kinds share one storage convention: only the SHA-256 hex of
// the plaintext is persisted, plus a short "...xxxxxx" hint for the UI.
package apikey

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/runwisp/station-backend/internal/auth/runnertoken"
	"github.com/runwisp/station-backend/internal/domain"
)

// Mint returns a fresh plaintext token, its hash, and its display hint.
func Mint() (token, hash, hint string, err error) {
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return "", "", "", fmt.Errorf("apikey: read random: %w", err)
	}
	token = domain.APITokenPrefix + hex.EncodeToString(secret)
	return token, Hash(token), "..." + token[len(token)-6:], nil
}

// Hash is the stored digest of a plaintext token.
func Hash(token string) string { return runnertoken.Hash(token) }

// FromAuthorization returns the API token in an Authorization header value,
// or ok=false when the header is absent or carries some other credential
// (runner token, basic auth), so callers can fall through to cookie auth.
func FromAuthorization(header string) (token string, ok bool) {
	tok, err := runnertoken.FromAuthorization(header)
	if err != nil || !strings.HasPrefix(tok, domain.APITokenPrefix) {
		return "", false
	}
	return tok, true
}
