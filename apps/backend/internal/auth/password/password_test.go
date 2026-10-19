package password

import (
	"errors"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func TestHash_roundtrip(t *testing.T) {
	h, err := Hash("hunter2")
	if err != nil {
		t.Fatalf("Hash: %v", err)
	}
	if err := Check(h, "hunter2"); err != nil {
		t.Fatalf("Check: %v", err)
	}
}

func TestCheck_wrongPassword(t *testing.T) {
	h, _ := Hash("correct")
	err := Check(h, "wrong")
	if err == nil {
		t.Fatal("expected error for wrong password")
	}
	if !errors.Is(err, ErrMismatch) {
		t.Fatalf("expected ErrMismatch, got %v", err)
	}
}

func TestHash_cost12(t *testing.T) {
	h, err := Hash("secret")
	if err != nil {
		t.Fatalf("Hash: %v", err)
	}
	c, err := bcrypt.Cost([]byte(h))
	if err != nil {
		t.Fatalf("bcrypt.Cost: %v", err)
	}
	if c != 12 {
		t.Fatalf("cost = %d, want 12", c)
	}
}

// The constant-time dummy hash must be a valid bcrypt hash at the same cost as
// real ones, otherwise the user-missing login branch would cost a different
// amount of CPU and the enumeration oracle would reopen.
func TestDummyHash_cost12(t *testing.T) {
	c, err := bcrypt.Cost([]byte(dummyHash))
	if err != nil {
		t.Fatalf("dummyHash is not a valid bcrypt hash: %v", err)
	}
	if c != cost {
		t.Fatalf("dummyHash cost = %d, want %d", c, cost)
	}
	Dummy() // must not panic
}
