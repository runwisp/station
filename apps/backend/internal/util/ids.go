// Package util holds small pure helpers shared across service packages
// that would otherwise duplicate a one-line function per package.
package util

import (
	"crypto/rand"
	"strings"

	"github.com/oklog/ulid/v2"
)

// NewULID returns a fresh ULID string suitable for a row's primary key.
func NewULID() string {
	return ulid.MustNew(ulid.Now(), rand.Reader).String()
}

// NormalizeEmail lowercases and trims an address so identifiers stay
// consistent across signup, invite-accept, and lookup paths.
func NormalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}
