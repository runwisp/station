package httpx

import "testing"

// The invite page's token never reaches the access log; other paths do as is.
func TestLoggedPath(t *testing.T) {
	for in, want := range map[string]string{
		"/invite/01JH8Z6Q4V3N2M1K0P9R8S7T6W.c2lnbmF0dXJl": "/invite/[redacted]",
		"/ping/rwping_7f3a9c/backup":                      "/ping/[redacted]/backup",
		"/api/v1/invites/lookup":                          "/api/v1/invites/lookup",
		"/runs/abc":                                       "/runs/abc",
	} {
		if got := loggedPath(in); got != want {
			t.Errorf("loggedPath(%q) = %q, want %q", in, got, want)
		}
	}
}
