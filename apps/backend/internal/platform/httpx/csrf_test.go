package httpx

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Only a header BearerAuth would take as an API token skips the check: an
// oversized "rwapi_" value leaves the cookie session in charge, so a
// cross-site POST carrying it is refused like any other.
func TestCSRFSkipsOnlyRealAPITokens(t *testing.T) {
	h := CSRF(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	for name, c := range map[string]struct {
		auth string
		want int
	}{
		"api token":     {"Bearer rwapi_" + strings.Repeat("a", 64), http.StatusNoContent},
		"oversized":     {"Bearer rwapi_" + strings.Repeat("a", 1100), http.StatusForbidden},
		"runner token":  {"Bearer rwrun_" + strings.Repeat("a", 64), http.StatusForbidden},
		"no credential": {"", http.StatusForbidden},
	} {
		req := httptest.NewRequest(http.MethodPost, "http://station.example/api/v1/x", nil)
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		req.Header.Set("Authorization", c.auth)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != c.want {
			t.Errorf("%s: status %d, want %d", name, rec.Code, c.want)
		}
	}
}
