// Package secretbox encrypts small secret strings for at-rest storage in the
// per-org DB (notifier credentials: webhook URLs, bot tokens, SMTP passwords).
//
// Scope: we encrypt notifier
// *credentials*, not notification *content*. Inbox rows, titles, and bodies are
// stored in cleartext like any other org data; only the third-party channel
// secrets that grant send access (Slack/Telegram tokens, SMTP passwords,
// webhook auth headers) are sealed here. This is standard secrets-at-rest for
// channel credentials: a leaked database backup must not hand an attacker the
// keys to post into an org's Slack.
//
// Scheme: AES-256-GCM with a random 12-byte nonce per message. The wire form
// is "v1:" + base64(nonce || ciphertext||tag). The version prefix lets us
// rotate the scheme later without ambiguity. A zero-value (disabled) Box
// refuses to seal: callers that hold secrets must fail loudly rather than
// persist plaintext.
package secretbox

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"golang.org/x/crypto/hkdf"
)

const wirePrefix = "v1:"

// ErrDisabled is returned by Seal/Open when the Box has no key. It means the
// operator never configured a notifier-secret key; callers should surface a
// clear "secret storage not configured" error instead of writing plaintext.
var ErrDisabled = errors.New("secretbox: encryption key not configured")

// Box seals and opens secret strings. The zero value is disabled.
type Box struct {
	aead cipher.AEAD
}

// New builds a Box from a 32-byte key. Pass a nil/empty key to get a disabled
// Box (Seal/Open return ErrDisabled).
func New(key []byte) (*Box, error) {
	if len(key) == 0 {
		return &Box{}, nil
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("secretbox: key must be 32 bytes, got %d", len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("secretbox: new cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("secretbox: new gcm: %w", err)
	}
	return &Box{aead: aead}, nil
}

// DeriveKey expands an arbitrary-length operator secret into a 32-byte key via
// HKDF-SHA256 with a fixed info label. It gives key separation from the input
// (e.g. the auth session key) so the same operator secret used elsewhere never
// equals the data-at-rest key. Used as the fallback when no dedicated
// notifier-secret key is configured.
func DeriveKey(secret []byte, info string) ([]byte, error) {
	if len(secret) == 0 {
		return nil, ErrDisabled
	}
	r := hkdf.New(sha256.New, secret, nil, []byte(info))
	key := make([]byte, 32)
	if _, err := io.ReadFull(r, key); err != nil {
		return nil, fmt.Errorf("secretbox: derive key: %w", err)
	}
	return key, nil
}

// Enabled reports whether the Box can seal/open (has a key).
func (b *Box) Enabled() bool { return b != nil && b.aead != nil }

// Seal encrypts plaintext, returning the "v1:"-prefixed wire string.
func (b *Box) Seal(plaintext string) (string, error) {
	if !b.Enabled() {
		return "", ErrDisabled
	}
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("secretbox: nonce: %w", err)
	}
	ct := b.aead.Seal(nonce, nonce, []byte(plaintext), nil)
	return wirePrefix + base64.StdEncoding.EncodeToString(ct), nil
}

// Open decrypts a wire string produced by Seal.
func (b *Box) Open(wire string) (string, error) {
	if !b.Enabled() {
		return "", ErrDisabled
	}
	if !strings.HasPrefix(wire, wirePrefix) {
		return "", errors.New("secretbox: unrecognized ciphertext format")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(wire, wirePrefix))
	if err != nil {
		return "", fmt.Errorf("secretbox: base64: %w", err)
	}
	ns := b.aead.NonceSize()
	if len(raw) < ns {
		return "", errors.New("secretbox: ciphertext too short")
	}
	nonce, ct := raw[:ns], raw[ns:]
	pt, err := b.aead.Open(nil, nonce, ct, nil)
	if err != nil {
		return "", fmt.Errorf("secretbox: open: %w", err)
	}
	return string(pt), nil
}

// OpenAll opens every value of sealed (task or runner secrets: name to
// sealed value), nil when there are none. failed lists, sorted, the names
// whose value didn't open: sealed under another key (the auth secret was
// changed) or not sealed at all.
func (b *Box) OpenAll(sealed map[string]string) (plain map[string]string, failed []string) {
	if len(sealed) == 0 {
		return nil, nil
	}
	plain = make(map[string]string, len(sealed))
	for name, wire := range sealed {
		v, err := b.Open(wire)
		if err != nil {
			failed = append(failed, name)
			continue
		}
		plain[name] = v
	}
	slices.Sort(failed)
	return plain, failed
}
