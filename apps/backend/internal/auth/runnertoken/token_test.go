package runnertoken

import (
	"bytes"
	"strings"
	"testing"

	"github.com/runwisp/station-backend/internal/auth/orgtoken"
	"github.com/runwisp/station-backend/internal/auth/runnerpsk"
	"github.com/runwisp/station-backend/internal/domain"
)

func TestMint(t *testing.T) {
	for _, id := range []string{"a", "org-abc", "my-company-a1b2", "-0z"} {
		tok, hash, key, hint, err := Mint(id)
		if err != nil {
			t.Fatalf("mint %q: %v", id, err)
		}
		if !strings.HasPrefix(tok, "rwrun_") || strings.Contains(tok, ".") {
			t.Fatalf("token %q: want rwrun_<base62>", tok)
		}
		if got := orgtoken.Org(strings.TrimPrefix(tok, "rwrun_"), domain.RunnerTokenSecretBytes); got != id {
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
