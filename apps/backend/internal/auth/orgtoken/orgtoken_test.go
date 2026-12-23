package orgtoken

import (
	"strings"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	for _, id := range []string{"a", "org-abc", "my-company-a1b2", "-0z", strings.Repeat("z", 64)} {
		for _, size := range []int{16, 32} {
			tok, err := New(id, size)
			if err != nil {
				t.Fatalf("new %q: %v", id, err)
			}
			if got := Org(tok, size); got != id {
				t.Errorf("%q holds org %q, want %q", tok, got, id)
			}
			for _, bad := range []string{"0" + tok, "+" + tok, "-" + tok, tok + "_", tok + " "} {
				if got := Org(bad, size); got != "" {
					t.Errorf("%q holds org %q, want none", bad, got)
				}
			}
		}
	}
	for _, bad := range []string{"", "Org", "org.1", "ořg"} {
		if _, err := New(bad, 16); err == nil {
			t.Errorf("new %q: want an error", bad)
		}
	}
	for _, bad := range []string{"", "0", "x", "acme_x"} {
		if got := Org(bad, 16); got != "" {
			t.Errorf("%q holds org %q, want none", bad, got)
		}
	}
}
