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

// TestRunEndsOpenStreams pins that an open SSE stream doesn't hold a graceful
// stop: http.Server.Shutdown waits for in-flight handlers, and a stream only
// returns once its request context ends.
func TestRunEndsOpenStreams(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	t.Setenv("RUNWISP_AUTH_SECRET_KEY", strings.Repeat("k", 64))
	t.Setenv("RUNWISP_DATA_DIR", t.TempDir())
	t.Setenv("RUNWISP_HTTP_ADDR", addr)
	t.Setenv("RUNWISP_DATABASE_URL", "postgres://127.0.0.1:1/unused")
	cfg, err := config.LoadAPI()
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.DiscardHandler)
	mq, err := providers.OpenMessaging(logger)
	if err != nil {
		t.Fatal(err)
	}
	defer mq.Close()
	storage, err := providers.OpenStorage(cfg.Storage, cfg.Auth.SecretKey)
	if err != nil {
		t.Fatal(err)
	}
	// The stream checks the session's membership in org1 on the way in.
	db := dbtest.Platform(t)
	repo := platformrepo.New(db, nil)
	now := time.Now().UTC()
	uid := "u1"
	if _, err := repo.InsertOrganization(t.Context(), domain.Organization{ID: "org1", Name: "Org", Status: domain.OrgActive, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.InsertUser(t.Context(), domain.User{ID: uid, Name: "U", Email: "u@example.com", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.InsertMember(t.Context(), domain.Member{ID: "m1", OrgID: "org1", UserID: &uid, Permissions: []string{"notifications.read"}, Status: domain.MemberActive}); err != nil {
		t.Fatal(err)
	}
	stores := appstate.NewAPIStores(appstate.NewState(appstate.StateDeps{PlatformDB: db, Logger: logger}))
	stores.Sessions = sessionStub{sess: core.Session{UserID: uid, ActiveOrgID: "org1", Permissions: []string{"notifications.read"}}}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, logger, cfg, Infra{
			Metrics:    metrics.New(metrics.ServiceStation),
			Stores:     stores,
			MQ:         mq,
			Storage:    storage,
			PlatformDB: db,
		})
	}()

	req, err := http.NewRequest(http.MethodGet, "http://"+addr+"/api/v1/orgs/org1/notifications/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(&http.Cookie{Name: cfg.Auth.CookieName, Value: "s"})
	var resp *http.Response
	for range 100 { // the listener comes up in the background; ~5 s max
		if resp, err = http.DefaultClient.Do(req); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("open stream: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("stream status = %d, want 200", resp.StatusCode)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run = %v, want nil", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run still waiting on the open stream 2s after cancel")
	}
}
