package runnertoken

import (
	"strings"
	"testing"

	"github.com/runwisp/station-backend/internal/auth/runnerpsk"
	"github.com/runwisp/station-backend/internal/domain"
)

func TestMint(t *testing.T) {
	tok, hash, key, hint, err := Mint("org-abc", "runner-xyz")
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	org, ok := runnerpsk.TokenOrg(tok)
	if !ok || org != "org-abc" || !strings.HasPrefix(tok, domain.RunnerTokenPrefix+"org-abc.runner-xyz.") {
		t.Fatalf("token %q: want rwrun_org-abc.runner-xyz.<secret>", tok)
	}
	if hash != Hash(tok) || len(hash) != 64 {
		t.Fatalf("hash = %q, want Hash(token)", hash)
	}
	if string(key) != string(runnerpsk.TokenKey(tok)) {
		t.Fatal("key is not the token key")
	}
	if !strings.HasPrefix(hint, "...") || len(hint) != 9 || !strings.HasSuffix(tok, hint[3:]) {
		t.Fatalf("hint = %q, want the token's last 6 characters", hint)
	}
	if other, _, _, _, _ := Mint("org-abc", "runner-xyz"); other == tok {
		t.Fatal("two mints gave the same token")
	}
}

func TestHashIsDeterministic(t *testing.T) {
	a, b := Hash("rwrun_abc"), Hash("rwrun_abc")
	if a != b {
		t.Fatal("hash not deterministic")
	}
	if a == Hash("rwrun_xyz") {
		t.Fatal("hash collides for different inputs")
	}
}

func TestFromAuthorization(t *testing.T) {
	cases := []struct {
		header string
		want   string
		err    bool
	}{
		{"", "", true},
		{"Bearer", "", true},
		{"Bearer ", "", true},
		{"Bearer rwrun_abc", "rwrun_abc", false},
		{"bearer rwrun_abc", "rwrun_abc", false},
		{"Token rwrun_abc", "", true},
		{"Bearer " + strings.Repeat("z", MaxTokenBytes+1), "", true},
	}
	for _, c := range cases {
		got, err := FromAuthorization(c.header)
		if (err != nil) != c.err {
			t.Errorf("header %q: err = %v, want err=%v", c.header, err, c.err)
		}
		if got != c.want {
			t.Errorf("header %q: got %q, want %q", c.header, got, c.want)
		}
	}
}
