package runnertoken

import (
	"bytes"
	"strings"
	"testing"

	"github.com/runwisp/station-backend/internal/auth/runnerpsk"
)

func TestMint(t *testing.T) {
	tok, hash, key, hint, err := Mint("org-abc", "runner-xyz")
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	if !strings.HasPrefix(tok, "rwrun_org-abc.runner-xyz.") || len(tok) < len("rwrun_org-abc.runner-xyz.")+40 {
		t.Fatalf("token %q: want rwrun_org-abc.runner-xyz.<secret>", tok)
	}
	if hash != runnerpsk.TokenHash(tok) || !bytes.Equal(key, runnerpsk.TokenKey(tok)) {
		t.Fatal("hash or key don't match the token")
	}
	if hint != "..."+tok[len(tok)-6:] {
		t.Fatalf("hint = %q, want the token's last 6 characters", hint)
	}
	if other, _, _, _, _ := Mint("org-abc", "runner-xyz"); other == tok {
		t.Fatal("two mints gave the same token")
	}
}
