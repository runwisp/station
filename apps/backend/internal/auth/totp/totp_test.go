package totp

import (
	"testing"
	"time"
)

// The RFC 6238 appendix B vectors for SHA-1, cut to 6 digits.
func TestCodeRFC6238(t *testing.T) {
	secret := b32.EncodeToString([]byte("12345678901234567890"))
	for unix, want := range map[int64]string{
		59: "287082", 1111111109: "081804", 1111111111: "050471",
		1234567890: "005924", 2000000000: "279037", 20000000000: "353130",
	} {
		if got, err := Code(secret, Step(time.Unix(unix, 0))); err != nil || got != want {
			t.Errorf("at %d: %q, %v; want %q", unix, got, err, want)
		}
	}
}

// A code counts one step early or late, never further, and never again once
// it (or a later one) was used.
func TestMatchWindowAndReuse(t *testing.T) {
	secret, now := NewSecret(), time.Unix(1_800_000_000, 0)
	at := Step(now)
	for offset, want := range map[int64]bool{-2: false, -1: true, 0: true, 1: true, 2: false} {
		code, _ := Code(secret, at+offset)
		if step, ok, err := Match(secret, code, now, 0); err != nil || ok != want || (ok && step != at+offset) {
			t.Errorf("offset %d: step %d, ok %v, err %v; want ok %v", offset, step, ok, err, want)
		}
	}
	code, _ := Code(secret, at)
	for _, last := range []int64{at, at + 1} {
		if _, ok, _ := Match(secret, code, now, last); ok {
			t.Errorf("code for step %d accepted after step %d was used", at, last)
		}
	}
	if _, _, err := Match("not base32!", code, now, 0); err == nil {
		t.Error("a broken secret must be an error, not a mismatch")
	}
}

func TestURI(t *testing.T) {
	got := URI("RunWisp st.example", "a+b@x.test", "ABC")
	if want := "otpauth://totp/RunWisp%20st.example:a+b@x.test?secret=ABC&issuer=RunWisp%20st.example"; got != want {
		t.Errorf("URI = %q, want %q", got, want)
	}
}

func TestRecoveryCodes(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range NewRecoveryCodes() {
		if n := Normalize(c); len(n) != recoveryChars || IsCode(n) || seen[n] {
			t.Errorf("recovery code %q", c)
		} else {
			seen[n] = true
		}
	}
	if len(seen) != recoveryCodes {
		t.Errorf("%d codes, want %d", len(seen), recoveryCodes)
	}
	if HashRecoveryCode(" ABCD-efgh ijkl-mnop") != HashRecoveryCode("abcdefghijklmnop") {
		t.Error("spacing and case must not matter")
	}
	if !IsCode(Normalize("123 456")) || IsCode("12345a") || IsCode("1234567") {
		t.Error("IsCode")
	}
}
