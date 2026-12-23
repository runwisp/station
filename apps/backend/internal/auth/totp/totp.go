// Package totp is the authenticator-app half of two-factor sign-in: RFC 6238
// one-time codes with the parameters every app supports (HMAC-SHA1, 6 digits,
// 30 seconds), and the recovery codes that stand in for the app.
package totp

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // what authenticator apps implement; HMAC doesn't need collision resistance
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"
	"time"
)

const (
	digits = 6
	period = 30 // seconds a code lasts
	// skew is how many steps either side of now still count, for a phone whose
	// clock is off or a code typed as it changes.
	skew = 1
	// secretBytes is RFC 4226's recommended key length.
	secretBytes = 20
)

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewSecret draws a random secret, in the base32 form apps take.
func NewSecret() string {
	b := make([]byte, secretBytes)
	_, _ = rand.Read(b) // never fails (crypto/rand)
	return b32.EncodeToString(b)
}

// URI is the otpauth:// link behind the QR code. issuer and account are what
// the app lists the code under.
func URI(issuer, account, secret string) string {
	return "otpauth://totp/" + url.PathEscape(issuer+":"+account) +
		"?secret=" + secret + "&issuer=" + url.PathEscape(issuer)
}

// Code is secret's code for a time step.
func Code(secret string, step int64) (string, error) {
	key, err := b32.DecodeString(secret)
	if err != nil {
		return "", fmt.Errorf("totp: secret: %w", err)
	}
	mac := hmac.New(sha1.New, key)
	_ = binary.Write(mac, binary.BigEndian, step)
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	n := binary.BigEndian.Uint32(sum[off:]) & 0x7fffffff
	return fmt.Sprintf("%0*d", digits, n%1_000_000), nil
}

// Step is the time step t falls in.
func Step(t time.Time) int64 { return t.Unix() / period }

// Match returns the step code is valid for around now, looking only at steps
// after last (the newest one already used), so no code works twice.
func Match(secret, code string, now time.Time, last int64) (step int64, ok bool, err error) {
	at := Step(now)
	for step := max(at-skew, last+1); step <= at+skew; step++ {
		want, err := Code(secret, step)
		if err != nil {
			return 0, false, err
		}
		if subtle.ConstantTimeCompare([]byte(want), []byte(code)) == 1 {
			return step, true, nil
		}
	}
	return 0, false, nil
}

const (
	recoveryCodes = 10
	// recoveryChars of base32 are 80 random bits, too many to guess even with
	// the hashes at hand, so they are hashed like tokens, not like passwords.
	recoveryChars = 16
)

// NewRecoveryCodes draws a fresh set, as shown to the user ("abcd-efgh-...").
func NewRecoveryCodes() []string {
	codes := make([]string, recoveryCodes)
	for i := range codes {
		c := strings.ToLower(rand.Text()[:recoveryChars])
		codes[i] = c[:4] + "-" + c[4:8] + "-" + c[8:12] + "-" + c[12:]
	}
	return codes
}

// Normalize strips what people and apps put between a code's characters.
func Normalize(code string) string {
	return strings.ToLower(strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimSpace(code)))
}

// IsCode reports whether a normalized code is an app's rather than a recovery
// code.
func IsCode(code string) bool {
	return len(code) == digits && strings.Trim(code, "0123456789") == ""
}

// HashRecoveryCode is what the station stores of a recovery code.
func HashRecoveryCode(code string) string {
	sum := sha256.Sum256([]byte(Normalize(code)))
	return hex.EncodeToString(sum[:])
}
