package session

import (
	"strings"
	"testing"
)

func TestParseToken(t *testing.T) {
	cases := []struct {
		name       string
		in         string
		wantUser   string
		wantSuffix string
		wantOK     bool
	}{
		{"v2", "userA.v2.secret", "userA", DigestOf("secret"), true},
		{"unversioned", "userA.shortB", "", "", false},
		{"no dot", "noDot", "", "", false},
		{"empty suffix", "userOnly.", "", "", false},
		{"empty user", ".shortOnly", "", "", false},
		{"v2 empty secret", "userA.v2.", "", "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			u, suffix, ok := ParseToken(c.in)
			if ok != c.wantOK {
				t.Fatalf("ParseToken(%q) ok = %v, want %v", c.in, ok, c.wantOK)
			}
			if !ok {
				return
			}
			if u != c.wantUser || suffix != c.wantSuffix {
				t.Errorf("ParseToken(%q) = (%q, %q), want (%q, %q)", c.in, u, suffix, c.wantUser, c.wantSuffix)
			}
		})
	}
}

// TestParseToken_v2Digest asserts a v2 token's key suffix is the SHA-256 digest
// of its secret (never the secret itself) so the store never persists the secret.
func TestParseToken_v2Digest(t *testing.T) {
	token, digest, err := MintToken("user1")
	if err != nil {
		t.Fatalf("MintToken: %v", err)
	}
	user, suffix, ok := ParseToken(token)
	if !ok {
		t.Fatalf("ParseToken(%q) not ok", token)
	}
	if user != "user1" {
		t.Errorf("user = %q, want user1", user)
	}
	if suffix != digest {
		t.Errorf("suffix = %q, want digest %q", suffix, digest)
	}
	// The raw secret must not equal the stored suffix.
	parts := strings.SplitN(token, ".", 3)
	if len(parts) != 3 {
		t.Fatalf("token %q not in 3 parts", token)
	}
	if parts[2] == suffix {
		t.Fatalf("stored suffix equals the raw secret, secret would be persisted")
	}
	if DigestOf(parts[2]) != suffix {
		t.Errorf("DigestOf(secret) = %q, want suffix %q", DigestOf(parts[2]), suffix)
	}
}
