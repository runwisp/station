package webui

import (
	"strings"
	"testing"
)

func TestContentSecurityPolicy_AssetsOrigin(t *testing.T) {
	same := contentSecurityPolicy([]byte(`<link href="/_app/immutable/entry/start.js" rel="modulepreload">`))
	if strings.Count(same, "https://") != 1 { // gravatar only
		t.Fatalf("a same-origin build must allow no other origin: %s", same)
	}

	csp := contentSecurityPolicy([]byte(`<link rel="icon" href="https://assets.example.com/favicon.svg">
<link href="https://assets.example.com/_app/immutable/entry/start.js" rel="modulepreload">`))
	for _, d := range []string{"default-src", "script-src", "style-src", "img-src"} {
		if !strings.Contains(csp, d+" 'self' https://assets.example.com") {
			t.Errorf("%s must allow the assets origin: %s", d, csp)
		}
	}
}
