package metrics_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/runwisp/station-backend/internal/platform/metrics"
)

func TestNewRegistryExposesAllVectors(t *testing.T) {
	t.Parallel()
	r := metrics.New(metrics.ServiceStation)

	r.HTTPRequests.WithLabelValues("/healthz", "GET", "200").Inc()
	r.DBQueries.WithLabelValues("platform", "ok").Inc()
	r.ExecutionsDispatch.WithLabelValues("dispatch").Inc()
	r.ExecutionsTerminal.WithLabelValues("succeeded").Inc()

	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/metrics", nil)
	r.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"runwisp_http_requests_total",
		"runwisp_db_queries_total",
		"runwisp_runs_dispatched_total",
		"runwisp_runs_terminal_total",
		"runwisp_hub_ws_connections",
		`service="station"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics output missing %q", want)
		}
	}
}

func TestInstrumentLabelsByChiRoute(t *testing.T) {
	t.Parallel()
	r := metrics.New(metrics.ServiceStation)
	mux := chi.NewRouter()
	mux.Use(r.Instrument())
	mux.Get("/api/v1/orgs/{orgId}", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/orgs/abc", nil))
	// Any token is a method to net/http; each made-up one must not be a series.
	mux.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("XMADEUP1", "/api/v1/orgs/abc", nil))

	out := httptest.NewRecorder()
	r.Handler().ServeHTTP(out, httptest.NewRequest("GET", "/metrics", nil))

	body := out.Body.String()
	if !strings.Contains(body, `route="/api/v1/orgs/{orgId}"`) {
		t.Errorf("expected chi route pattern in metrics, got:\n%s", body)
	}
	if strings.Contains(body, `route="/api/v1/orgs/abc"`) {
		t.Errorf("metrics leaked raw orgId path, cardinality unsafe")
	}
	if strings.Contains(body, "XMADEUP1") || !strings.Contains(body, `method="other"`) {
		t.Errorf("a made-up method became its own label value:\n%s", body)
	}
}

// Instrument's statusRecorder must expose Unwrap() so http.ResponseController
// can reach the real connection: the SSE handler clears the server
// WriteTimeout through it; without Unwrap every stream dies at ~30s.
func TestInstrumentPreservesResponseController(t *testing.T) {
	r := metrics.New(metrics.ServiceStation)
	var ctlErr error
	h := r.Instrument()(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		ctlErr = http.NewResponseController(w).SetWriteDeadline(time.Time{})
	}))
	srv := httptest.NewServer(h)
	defer srv.Close()
	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	_ = resp.Body.Close()
	if ctlErr != nil {
		t.Fatalf("SetWriteDeadline through the Instrument wrapper: %v", ctlErr)
	}
}
