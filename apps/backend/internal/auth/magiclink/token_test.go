package magiclink

import (
	"testing"
	"time"
)

var testKey = []byte("super-secret-test-key-32bytes!!!")

func TestGenerate_Verify_roundtrip(t *testing.T) {
	now := time.Now().UTC()
	expiresAt := now.Add(15 * time.Minute)

	fullToken := generate(testKey, "user@example.com", expiresAt)
	if fullToken == "" {
		t.Fatal("expected non-empty token")
	}
	if err := verify(testKey, "user@example.com", fullToken, expiresAt, now); err != nil {
		t.Fatalf("verify: %v", err)
	}
}

func TestVerify_Expired(t *testing.T) {
	past := time.Now().UTC().Add(-time.Minute)
	fullToken := generate(testKey, "user@example.com", past)

	err := verify(testKey, "user@example.com", fullToken, past, time.Now().UTC())
	if err == nil {
		t.Fatal("expected error for expired token")
	}
}

func TestVerify_WrongSignature(t *testing.T) {
	expiresAt := time.Now().UTC().Add(15 * time.Minute)
	fullToken := generate(testKey, "user@example.com", expiresAt)

	err := verify([]byte("wrong-key"), "user@example.com", fullToken, expiresAt, time.Now().UTC())
	if err == nil {
		t.Fatal("expected error for wrong signing key")
	}
}

func TestVerify_TamperedIdentifier(t *testing.T) {
	expiresAt := time.Now().UTC().Add(15 * time.Minute)
	fullToken := generate(testKey, "user@example.com", expiresAt)

	// Verify with a different identifier: signature should not match.
	err := verify(testKey, "attacker@evil.com", fullToken, expiresAt, time.Now().UTC())
	if err == nil {
		t.Fatal("expected error for tampered identifier")
	}
}

func TestVerify_MalformedToken(t *testing.T) {
	expiresAt := time.Now().UTC().Add(15 * time.Minute)

	cases := []string{"nodot", ".sigonly", "idonly.", ""}
	for _, c := range cases {
		err := verify(testKey, "user@example.com", c, expiresAt, time.Now().UTC())
		if err == nil {
			t.Errorf("verify(%q): expected error for malformed token", c)
		}
	}
}
