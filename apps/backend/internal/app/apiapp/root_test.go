package apiapp

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/runwisp/station-backend/internal/app/appstate"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/db/dbtest"
	platformrepo "github.com/runwisp/station-backend/internal/db/platform/repo"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/config"
	"github.com/runwisp/station-backend/internal/platform/metrics"
	"github.com/runwisp/station-backend/internal/platform/providers"
)

func TestMain(m *testing.M) { dbtest.Main(m) }

func named(name string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, name) })
}

// TestRootHandlerRouting pins which handler owns each path for every host
// shape: bare api (zero extras, pins the nil guards), WS without a blob store
// handler, and the full station (WS + blob store).
func TestRootHandlerRouting(t *testing.T) {
	const wsPath = "/api/v1/runner/ws"
	blobs := &providers.Storage{Handler: named("storage"), PathPrefix: "/_storage/"}
	noHandler := &providers.Storage{}

	// "ui" marks the webui fallback: an HTML body, which is the not-bundled hint
	// (503) or the SPA shell when a dashboard build is staged in webui/dist.
	cases := []struct {
		name string
		in   Infra
		path string
		want string
	}{
		{"bare api", Infra{Storage: noHandler}, "/api/v1/x", "api"},
		{"bare ws path is not mounted", Infra{Storage: noHandler}, wsPath, "404"},
		{"bare ui", Infra{Storage: noHandler}, "/runners", "ui"},

		{"ws", Infra{Storage: noHandler, HubWS: named("ws"), HubWSPath: wsPath}, wsPath, "ws"},
		{"ws with query", Infra{Storage: noHandler, HubWS: named("ws"), HubWSPath: wsPath}, wsPath + "?v=2", "ws"},
		{"ws host api", Infra{Storage: noHandler, HubWS: named("ws"), HubWSPath: wsPath}, "/api/v1/x", "api"},
		{"ws sibling path stays api", Infra{Storage: noHandler, HubWS: named("ws"), HubWSPath: wsPath}, "/api/v1/runner/other", "api"},
		{"ws host ui", Infra{Storage: noHandler, HubWS: named("ws"), HubWSPath: wsPath}, "/runners", "ui"},

		{"blob store", Infra{Storage: blobs, HubWS: named("ws"), HubWSPath: wsPath}, "/_storage/org/x.log.gz", "storage"},
		{"full ws", Infra{Storage: blobs, HubWS: named("ws"), HubWSPath: wsPath}, wsPath, "ws"},
		{"full ui", Infra{Storage: blobs}, "/runners", "ui"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			api := chi.NewRouter()
			api.Get("/api/v1/x", named("api").ServeHTTP)
			api.Post("/api/v1/runner/other", named("api").ServeHTTP)
			api.Get("/api/v1/runner/other", named("api").ServeHTTP)
			h := rootHandler(api, config.APIConfig{}, c.in, slog.New(slog.DiscardHandler))

			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, c.path, nil))
			got := rec.Body.String()
			switch {
			case rec.Code == http.StatusNotFound:
				got = "404"
			case strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html"):
				got = "ui"
			}
			if got != c.want {
				t.Errorf("GET %s = %q (status %d), want %q", c.path, got, rec.Code, c.want)
			}
		})
	}
}

// sessionStub resolves every cookie to one session; the nil SessionStore it
// carries panics if Run reaches for anything else.
type sessionStub struct {
	core.SessionStore
	sess core.Session
}

func (s sessionStub) Lookup(context.Context, string) (core.Session, bool, error) {
	return s.sess, true, nil
}

