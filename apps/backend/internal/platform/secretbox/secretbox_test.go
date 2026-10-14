package secretbox

import (
	"strings"
	"testing"
)

func testKey() []byte {
	k := make([]byte, 32)
	for i := range k {
		k[i] = byte(i)
	}
	return k
}

func TestSealOpenRoundTrip(t *testing.T) {
	b, err := New(testKey())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	for _, pt := range []string{"", "hunter2", "https://hooks.slack.com/xxx", strings.Repeat("x", 4096)} {
		wire, err := b.Seal(pt)
		if err != nil {
			t.Fatalf("Seal(%q): %v", pt, err)
		}
		if !strings.HasPrefix(wire, wirePrefix) {
			t.Fatalf("Seal output missing version prefix: %q", wire)
		}
		got, err := b.Open(wire)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		if got != pt {
			t.Fatalf("round-trip mismatch: got %q want %q", got, pt)
		}
	}
}

func TestSealNonceIsRandom(t *testing.T) {
	b, _ := New(testKey())
	a, _ := b.Seal("same")
	c, _ := b.Seal("same")
	if a == c {
		t.Fatal("two Seals of identical plaintext produced identical ciphertext (nonce reuse)")
	}
}

func TestOpenRejectsTamper(t *testing.T) {
	b, _ := New(testKey())
	wire, _ := b.Seal("secret")
	// Flip a byte in the base64 body.
	tampered := wire[:len(wire)-2] + "AA"
	if _, err := b.Open(tampered); err == nil {
		t.Fatal("Open accepted tampered ciphertext")
	}
}

func TestOpenWrongKey(t *testing.T) {
	box, _ := New(testKey())
	wire, _ := box.Seal("secret")
	other := testKey()
	other[0] ^= 0xff
	wrong, _ := New(other)
	if _, err := wrong.Open(wire); err == nil {
		t.Fatal("Open with wrong key succeeded")
	}
}

func TestDisabledBox(t *testing.T) {
	b, err := New(nil)
	if err != nil {
		t.Fatalf("New(nil): %v", err)
	}
	if b.Enabled() {
		t.Fatal("nil-key Box reports Enabled")
	}
	if _, err := b.Seal("x"); err != ErrDisabled {
		t.Fatalf("Seal on disabled box = %v, want ErrDisabled", err)
	}
	if _, err := b.Open("v1:abc"); err != ErrDisabled {
		t.Fatalf("Open on disabled box = %v, want ErrDisabled", err)
	}
}

func TestBadKeyLength(t *testing.T) {
	if _, err := New([]byte("short")); err == nil {
		t.Fatal("New accepted a 5-byte key")
	}
}

func TestDeriveKeyDeterministicAndSeparated(t *testing.T) {
	secret := []byte("operator-auth-secret")
	k1, err := DeriveKey(secret, "runwisp-notify-secrets-v1")
	if err != nil {
		t.Fatalf("DeriveKey: %v", err)
	}
	if len(k1) != 32 {
		t.Fatalf("derived key length = %d, want 32", len(k1))
	}
	k2, _ := DeriveKey(secret, "runwisp-notify-secrets-v1")
	if string(k1) != string(k2) {
		t.Fatal("DeriveKey not deterministic")
	}
	// Different info label → different key (separation).
	k3, _ := DeriveKey(secret, "some-other-purpose")
	if string(k1) == string(k3) {
		t.Fatal("DeriveKey produced the same key for different info labels")
	}
	if _, err := DeriveKey(nil, "x"); err != ErrDisabled {
		t.Fatalf("DeriveKey(nil) = %v, want ErrDisabled", err)
	}
}
