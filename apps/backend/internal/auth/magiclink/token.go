package magiclink

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"
)

// generate creates a new signed magic-link token for identifier, valid until
// expiresAt. Its hash is stored in verifications and the token itself goes
// into the email link.
//
// Format: {shortULID}.{base64url(HMAC-SHA256(key, shortULID+identifier+expiresAt.Unix))}
func generate(key []byte, identifier string, expiresAt time.Time) string {
	id := ulid.MustNew(ulid.Now(), rand.Reader).String()
	return id + "." + sign(key, id, identifier, expiresAt)
}

// verify checks that fullToken was produced by generate for identifier and has
// not expired.
func verify(key []byte, identifier, fullToken string, expiresAt time.Time, now time.Time) error {
	if now.After(expiresAt) {
		return fmt.Errorf("magiclink: verify: token expired")
	}
	parts := strings.SplitN(fullToken, ".", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return fmt.Errorf("magiclink: verify: malformed token")
	}
	expected := sign(key, parts[0], identifier, expiresAt)
	if !hmac.Equal([]byte(parts[1]), []byte(expected)) {
		return fmt.Errorf("magiclink: verify: invalid signature")
	}
	return nil
}

// TokenHash is what the verifications table stores for a token: its SHA-256,
// hex. Like session and API tokens, a leaked database row can't be replayed
// as a reset, verification or invite link, since the link carries the token
// and the row only its hash.
func TokenHash(fullToken string) string {
	sum := sha256.Sum256([]byte(fullToken))
	return hex.EncodeToString(sum[:])
}

func sign(key []byte, tokenID, identifier string, expiresAt time.Time) string {
	msg := tokenID + identifier + strconv.FormatInt(expiresAt.Unix(), 10)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(msg))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
