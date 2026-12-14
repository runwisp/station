package authsvc

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"strings"
)

// Device tokens (OWASP's "device cookies"): a browser that signed in to an
// address gets a token bound to it, and its later password checks for that
// address count against the token instead of the address. Someone guessing at
// the address from elsewhere then can't keep its owner from signing in.

func (s *Service) deviceMAC(email, nonce string) []byte {
	m := hmac.New(sha256.New, []byte(s.cfg.SecretKey))
	m.Write([]byte("device\x00" + email + "\x00" + nonce))
	return m.Sum(nil)
}

// newDevice issues a device token for the (normalized) address.
func (s *Service) newDevice(email string) string {
	nonce := rand.Text()
	return nonce + "." + base64.RawURLEncoding.EncodeToString(s.deviceMAC(email, nonce))
}

// throttleKey is what a sign-in to email from a browser holding device counts
// against: the token when it was issued for email, else the address. Emails
// can't hold a NUL, so the two never collide.
func (s *Service) throttleKey(email, device string) string {
	nonce, mac, ok := strings.Cut(device, ".")
	if !ok {
		return email
	}
	got, err := base64.RawURLEncoding.DecodeString(mac)
	if err != nil || !hmac.Equal(got, s.deviceMAC(email, nonce)) {
		return email
	}
	return "device\x00" + nonce
}
