// Package runnertoken implements the runner-token codec: msgpack +
// base62 + sha256-hash. No DB; pure logic so the codec can be reused by the
// runner-auth responder.
package runnertoken

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/vmihailenco/msgpack/v5"

	"github.com/runwisp/station-backend/internal/domain"
)

// MaxTokenBytes bounds a token before any decoding work. A minted token is a
// few hundred bytes at most (version, org id, runner id, 32-byte secret); a
// longer string cannot be valid, and the base62 decode is quadratic in its
// input length, so an unbounded attacker-supplied value would burn CPU.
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
// runner_tokens.hash), and the 6-character "...xxxxxx" hint shown in the UI.
func Mint(orgID, runnerID string) (token, hashHex, hint string, err error) {
	secret := make([]byte, domain.RunnerTokenSecretBytes)
	if _, err := rand.Read(secret); err != nil {
		return "", "", "", fmt.Errorf("runnertoken: read random secret: %w", err)
	}
	payload := []any{domain.RunnerTokenVersion, orgID, runnerID, secret}
	encoded, err := msgpack.Marshal(payload)
	if err != nil {
		return "", "", "", fmt.Errorf("runnertoken: encode payload: %w", err)
	}
	token = domain.RunnerTokenPrefix + base62EncodeBytes(encoded)
	hashHex = Hash(token)
	hint = "..." + token[len(token)-6:]
	return token, hashHex, hint, nil
}

// Hash returns the sha256-hex digest of the full token string. Used both by
// Mint and by the lookup path so the daemon's bytes-on-the-wire never land
// in a query.
func Hash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// Decode parses a token string back into its (orgID, runnerID) pair. Returns
// a typed *Error so the caller can map to 400/401.
func Decode(token string) (orgID, runnerID string, err error) {
	if len(token) > MaxTokenBytes || !strings.HasPrefix(token, domain.RunnerTokenPrefix) {
		return "", "", ErrInvalidTokenFormat
	}
	body := token[len(domain.RunnerTokenPrefix):]
	raw, decodeErr := base62DecodeBytes(body)
	if decodeErr != nil {
		return "", "", ErrInvalidToken
	}
	var payload []any
	if err := msgpack.Unmarshal(raw, &payload); err != nil {
		return "", "", ErrInvalidToken
	}
	if len(payload) < 3 {
		return "", "", ErrInvalidToken
	}
	o, ok := payload[1].(string)
	if !ok {
		return "", "", ErrInvalidToken
	}
	r, ok := payload[2].(string)
	if !ok {
		return "", "", ErrInvalidToken
	}
	return o, r, nil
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
