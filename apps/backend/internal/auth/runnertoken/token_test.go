package runnertoken

import (
	"bytes"
	"math/big"
	"strings"
	"testing"

	"github.com/runwisp/station-backend/internal/auth/runnerpsk"
)

// org reads the org back the way the daemon does (its psk.TokenOrg).
func org(t *testing.T, tok string) string {
	t.Helper()
	n, ok := new(big.Int).SetString(strings.TrimPrefix(tok, "rwrun_"), 62)
	if !ok {
		t.Fatalf("token %q is not base62", tok)
	}
	n.Rsh(n, 256)
	var b strings.Builder
	d := new(big.Int)
	for n.Sign() > 0 {
		n.DivMod(n, big.NewInt(38), d)
		if d.Sign() == 0 {
			t.Fatalf("token %q has a zero org digit", tok)
		}
		b.WriteByte(orgAlphabet[d.Int64()-1])
	}
	return b.String()
}

func TestMint(t *testing.T) {
	for _, id := range []string{"a", "org-abc", "my-company-a1b2", "-0z"} {
		tok, hash, key, hint, err := Mint(id)
		if err != nil {
			t.Fatalf("mint %q: %v", id, err)
		}
		if !strings.HasPrefix(tok, "rwrun_") || strings.Contains(tok, ".") {
			t.Fatalf("token %q: want rwrun_<base62>", tok)
		}
		if got := org(t, tok); got != id {
			t.Fatalf("token %q holds org %q, want %q", tok, got, id)
		}
		if hash != runnerpsk.TokenHash(tok) || !bytes.Equal(key, runnerpsk.TokenKey(tok)) {
			t.Fatal("hash or key don't match the token")
		}
		if hint != "..."+tok[len(tok)-6:] {
			t.Fatalf("hint = %q, want the token's last 6 characters", hint)
		}
		if other, _, _, otherHint, _ := Mint(id); other == tok || otherHint == hint {
			t.Fatal("two mints gave the same token or hint")
		}
	}
	for _, bad := range []string{"", "Org", "org.1", "ořg"} {
		if _, _, _, _, err := Mint(bad); err == nil {
			t.Fatalf("mint %q: want an error", bad)
		}
	}
}
