// Package runnertoken mints runner tokens (rwrun_<orgId>.<runnerId>.<secret>)
// and hashes them. No DB; pure logic. The daemon never sends its token: it
// authenticates with the token key (runnerpsk.TokenKey), which Mint returns
// for the station to store.
package runnertoken

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/runwisp/station-backend/internal/auth/runnerpsk"
	"github.com/runwisp/station-backend/internal/domain"
)

// MaxTokenBytes bounds a bearer token (FromAuthorization, used by API keys)
// before any work on it.
const MaxTokenBytes = 1024

// Error codes for a rejected runner token. Maps cleanly to
// HTTP 400/401 at the handler boundary.
type ErrorCode string

const (
	ErrCodeMissingAuthorization ErrorCode = "missing_authorization"
	ErrCodeInvalidTokenFormat   ErrorCode = "invalid_token_format"
	ErrCodeInvalidToken         ErrorCode = "invalid_token"
)

// Error is the typed error returned by Decode and friends. Pair with errors.As
// to recover the code at the handler / runner-auth responder boundary.
type Error struct {
	Code    ErrorCode
	Message string
}

func (e *Error) Error() string { return e.Message }

// Sentinel error values so callers can errors.Is. The Message field is the
// human-readable copy used by both the dashboard and the daemon.
var (
	ErrMissingAuthorization = &Error{Code: ErrCodeMissingAuthorization, Message: "missing Authorization header"}
	ErrInvalidTokenFormat   = &Error{Code: ErrCodeInvalidTokenFormat, Message: "invalid runner token format"}
	ErrInvalidToken         = &Error{Code: ErrCodeInvalidToken, Message: "invalid runner token"}
)

// Mint generates a fresh runner token. Returns the plaintext token (only ever
// returned once, by the create handler), its sha256-hex hash (stored in
// runner_tokens.hash, the token's public id), its token key (stored sealed,
// what the daemon handshake authenticates with) and the 6-character
// "...xxxxxx" hint shown in the UI.
func Mint(orgID, runnerID string) (token, hashHex string, key []byte, hint string, err error) {
	secret := make([]byte, domain.RunnerTokenSecretBytes)
	if _, err := rand.Read(secret); err != nil {
		return "", "", nil, "", fmt.Errorf("runnertoken: read random secret: %w", err)
	}
	token = domain.RunnerTokenPrefix + orgID + "." + runnerID + "." + base62EncodeBytes(secret)
	return token, Hash(token), runnerpsk.TokenKey(token), "..." + token[len(token)-6:], nil
}

// Hash returns the sha256-hex digest of the full token string: the token's
// public id, which the daemon names in auth:init.
func Hash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// FromAuthorization extracts a Bearer token from an HTTP Authorization header
// value. Returns ErrMissingAuthorization when the header is empty or
// malformed.
func FromAuthorization(header string) (string, error) {
	const bearer = "Bearer "
	header = strings.TrimSpace(header)
	if header == "" {
		return "", ErrMissingAuthorization
	}
	if len(header) < len(bearer) || !strings.EqualFold(header[:len(bearer)], bearer) {
		return "", ErrMissingAuthorization
	}
	tok := strings.TrimSpace(header[len(bearer):])
	if tok == "" {
		return "", ErrMissingAuthorization
	}
	if len(tok) > MaxTokenBytes {
		return "", ErrInvalidTokenFormat
	}
	return tok, nil
}
