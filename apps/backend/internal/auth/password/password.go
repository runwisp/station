package password

import (
	"fmt"

	"golang.org/x/crypto/bcrypt"
)

const cost = 12

// dummyHash is a precomputed cost-12 bcrypt hash of a throwaway password. It
// is never a real credential; its sole purpose is to let the login path spend
// one bcrypt compare on the user-missing branch so a non-existent email costs
// the same wall-clock time as a wrong password: closing the user-enumeration
// timing oracle. Generated once at cost 12 and pasted as a literal so startup
// pays nothing; regenerate if the cost ever changes.
const dummyHash = "$2a$12$Z9C0VoBJq5gvS3rr9KlWfeqiVC3wCsCs//fCg0XBs6XCAqMzLdJW2"

// ErrMismatch is returned by Check when the plaintext does not match the hash.
var ErrMismatch = bcrypt.ErrMismatchedHashAndPassword

// ErrTooLong is returned by Hash for passwords over bcrypt's 72-byte limit.
var ErrTooLong = bcrypt.ErrPasswordTooLong

// Hash returns a bcrypt hash of plain at cost 12.
func Hash(plain string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(plain), cost)
	if err != nil {
		return "", fmt.Errorf("password: hash: %w", err)
	}
	return string(b), nil
}

// Check returns nil if plain matches hash, ErrMismatch if not, or another
// error for corrupt hash inputs.
func Check(hash, plain string) error {
	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(plain)); err != nil {
		return fmt.Errorf("password: check: %w", err)
	}
	return nil
}

// Dummy performs one bcrypt compare against an internal throwaway hash and
// discards the result. Callers invoke it on the user-not-found login branch so
// that path costs the same as a real (wrong-password) compare, defeating
// timing-based user enumeration.
func Dummy() {
	_ = bcrypt.CompareHashAndPassword([]byte(dummyHash), []byte("x"))
}
