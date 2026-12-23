package checkinshandlers

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/runwisp/station-backend/internal/auth/orgtoken"
	"github.com/runwisp/station-backend/internal/services/api/checkinmgmt"
)

func TestExitCode(t *testing.T) {
	for raw, want := range map[string]int{
		"": 0, "0": 0, " 0\n": 0, "2": 2, "-1": -1, "TERM": 143, "sigkill": 137, "failure": 1, "99999999999999": 1,
	} {
		if got := exitCode(raw); got != want {
			t.Errorf("exitCode(%q) = %d, want %d", raw, got, want)
		}
	}
}

// A form that can't be read is refused, never taken as a success.
func TestPingBadForm(t *testing.T) {
	h := PingHandler(checkinmgmt.New(nil, nil, nil, nil, nil), nil, nil, slog.Default())
	const form = "application/x-www-form-urlencoded"
	for name, tc := range map[string]struct{ method, kind, body string }{
		"malformed":  {http.MethodPost, form, "exit=%zz"},
		"too large":  {http.MethodPost, form, "exit=1&x=" + strings.Repeat("a", maxPingBody)},
		"curl -F":    {http.MethodPost, "multipart/form-data; boundary=x", "--x\r\nContent-Disposition: form-data; name=\"exit\"\r\n\r\n1\r\n--x--\r\n"},
		"json":       {http.MethodPost, "application/json", `{"exit":1}`},
		"no type":    {http.MethodPost, "", "exit=1"},
		"GET a form": {http.MethodGet, form, "exit=1"},
	} {
		r := httptest.NewRequest(tc.method, "/ping/k/backup", strings.NewReader(tc.body))
		r.Header.Set("Content-Type", tc.kind)
		w := httptest.NewRecorder()
		h(w, r)
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", name, w.Code)
		}
	}
}

type countingLimiter map[string]int

func (c countingLimiter) Allow(_ context.Context, key, bucket string, _ int, _ time.Duration) (bool, time.Duration, error) {
	c[bucket] += len(key)
	return true, 0, nil
}

// What anyone can send isn't remembered before it is known to be short.
func TestPingLimiterKeys(t *testing.T) {
	seen := countingLimiter{}
	mux := chi.NewRouter()
	mux.Get(PingPath, PingHandler(checkinmgmt.New(nil, nil, nil, nil, nil), seen, func(*http.Request) string { return "192.0.2.1" }, slog.Default()))
	long := strings.Repeat("a", 100_000)
	packed, err := orgtoken.New("o", 16)
	if err != nil {
		t.Fatal(err)
	}
	key := checkinmgmt.PingKeyPrefix + packed
	for path, want := range map[string]int{
		"/ping/rwping_" + long + "/backup":         http.StatusNotFound,
		"/ping/" + key + "/" + long:                http.StatusBadRequest,
		"/ping/" + key + "/backup?machine=" + long: http.StatusBadRequest,
	} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != want {
			t.Errorf("%.40s: %d, want %d", path, w.Code, want)
		}
	}
	if seen["ping"] > 0 || seen["ping-ip"] == 0 {
		t.Errorf("limiter keys: %v", seen)
	}
}
