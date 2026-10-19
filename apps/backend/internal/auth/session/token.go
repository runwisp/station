package session

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
)

// Token format.
//
// A session cookie carries an opaque token whose first segment is the userID
// (so the owning user is known without a lookup) and whose remaining segments
// are the secret:
//
//	"{userID}.v2.{base64url(32 random bytes)}"
//
// The secret is 256 bits of crypto/rand. It is NEVER stored server-side:
// only its SHA-256 digest is, as the session row's id. Lookup recomputes the
// digest from the presented secret, so a store read (or a leaked backup)
// yields only digests, never live tokens.
const (
	tokenVersionV2 = "v2"

	// secretBytes is the entropy of a v2 secret: 256 bits.
	secretBytes = 32
)

// b64 is the unpadded, URL-safe base64 alphabet used for the v2 secret.
var b64 = base64.RawURLEncoding

// MintToken generates a fresh v2 session token and returns it alongside the
// SHA-256 digest of its secret. The digest is what the store persists (as the
// session row's id); the token is handed to the caller exactly once.
func MintToken(userID string) (token, digest string, err error) {
	secret := make([]byte, secretBytes)
	if _, err := rand.Read(secret); err != nil {
		return "", "", fmt.Errorf("session: mint token: read random: %w", err)
	}
	encoded := b64.EncodeToString(secret)
	token = userID + "." + tokenVersionV2 + "." + encoded
	return token, DigestOf(encoded), nil
}

// DigestOf returns the SHA-256-hex digest of a token secret. Hex keeps the
// digest ASCII-safe for use as the session row's id.
func DigestOf(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// ParseToken splits a cookie token into the userID and the id suffix that
// addresses its session row: the SHA-256 digest of the secret, so the secret
// never reaches the store.
//
// ok=false signals a malformed token: the caller treats it as "no session".
func ParseToken(token string) (userID, keySuffix string, ok bool) {
	userID, rest, found := strings.Cut(token, ".")
	if !found || userID == "" {
		return "", "", false
	}
	secret, isV2 := strings.CutPrefix(rest, tokenVersionV2+".")
	if !isV2 || secret == "" {
		return "", "", false
	}
	return userID, DigestOf(secret), true
}
