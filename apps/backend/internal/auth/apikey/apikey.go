// Package apikey mints and hashes org API tokens ("rwapi_" + 32 random bytes,
// hex). Only the SHA-256 hex of the plaintext is persisted, plus a short
// "...xxxxxx" hint for the UI.
package apikey

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/runwisp/station-backend/internal/domain"
)

// maxTokenBytes bounds a bearer token before any work on it.
const maxTokenBytes = 1024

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
func Hash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// FromAuthorization returns the API token in an Authorization header value,
// or ok=false when the header is absent or carries some other credential
// (basic auth, anything not rwapi_), so callers can fall through to cookie
// auth.
func FromAuthorization(header string) (token string, ok bool) {
	scheme, tok, found := strings.Cut(strings.TrimSpace(header), " ")
	tok = strings.TrimSpace(tok)
	if !found || !strings.EqualFold(scheme, "Bearer") || len(tok) > maxTokenBytes || !strings.HasPrefix(tok, domain.APITokenPrefix) {
		return "", false
	}
	return tok, true
}
