package notificationshandlers_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/testutil"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/config"
	"github.com/runwisp/station-backend/internal/platform/secretbox"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/services/api/notifymgmt"
	"github.com/runwisp/station-backend/internal/services/api/router"
)

// fakeRepo is a map-backed notifymgmt.Repo shared by every org (tests use one).
type fakeRepo struct {
	mu        sync.Mutex
	notifiers map[string]domain.Notifier
	routes    map[string]domain.NotificationRoute
}

func (f *fakeRepo) Open(context.Context, string) (notifymgmt.Repo, func(), error) {
	return f, func() {}, nil
}

func (f *fakeRepo) InsertNotifier(_ context.Context, n domain.Notifier) (domain.Notifier, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.notifiers[n.ID] = n
	return n, nil
}
func (f *fakeRepo) UpdateNotifier(_ context.Context, n domain.Notifier) (domain.Notifier, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.notifiers[n.ID]; !ok {
		return domain.Notifier{}, core.ErrNotFound
	}
	f.notifiers[n.ID] = n
	return n, nil
}
func (f *fakeRepo) GetNotifierByID(_ context.Context, id string) (domain.Notifier, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n, ok := f.notifiers[id]
	if !ok {
		return domain.Notifier{}, core.ErrNotFound
	}
	return n, nil
}
func (f *fakeRepo) ListNotifiers(context.Context) ([]domain.Notifier, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]domain.Notifier, 0, len(f.notifiers))
	for _, n := range f.notifiers {
		out = append(out, n)
	}
	return out, nil
}
func (f *fakeRepo) DeleteNotifier(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.notifiers[id]; !ok {
		return core.ErrNotFound
	}
	delete(f.notifiers, id)
	return nil
}
func (f *fakeRepo) InsertNotificationRoute(_ context.Context, r domain.NotificationRoute) (domain.NotificationRoute, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.routes[r.ID] = r
	return r, nil
}
func (f *fakeRepo) UpdateNotificationRoute(_ context.Context, r domain.NotificationRoute) (domain.NotificationRoute, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.routes[r.ID]; !ok {
		return domain.NotificationRoute{}, core.ErrNotFound
	}
	f.routes[r.ID] = r
	return r, nil
}
func (f *fakeRepo) GetNotificationRouteByID(_ context.Context, id string) (domain.NotificationRoute, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.routes[id]
	if !ok {
		return domain.NotificationRoute{}, core.ErrNotFound
	}
	return r, nil
}
func (f *fakeRepo) ListNotificationRoutes(context.Context) ([]domain.NotificationRoute, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]domain.NotificationRoute, 0, len(f.routes))
	for _, r := range f.routes {
		out = append(out, r)
	}
	return out, nil
}
func (f *fakeRepo) DeleteNotificationRoute(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.routes[id]; !ok {
		return core.ErrNotFound
	}
	delete(f.routes, id)
	return nil
}

// The inbox surface is not exercised here.
func (f *fakeRepo) ListNotificationMutes(context.Context) ([]domain.NotificationMute, error) {
	return nil, nil
}
func (f *fakeRepo) SetNotificationMute(context.Context, domain.NotificationMute, bool, time.Time) error {
	return nil
}
func (f *fakeRepo) ListNotifications(context.Context, string, *domain.NotificationScope, domain.NotificationFilter, int, string) ([]domain.Notification, error) {
	return nil, nil
}
func (f *fakeRepo) CountUnreadNotifications(context.Context, string, *domain.NotificationScope) (int64, error) {
	return 0, nil
}
func (f *fakeRepo) MarkNotificationRead(context.Context, string, *domain.NotificationScope, string, time.Time) error {
	return nil
}
func (f *fakeRepo) MarkNotificationUnread(context.Context, string, *domain.NotificationScope, string) error {
	return nil
}
func (f *fakeRepo) MarkAllNotificationsRead(context.Context, string, *domain.NotificationScope, time.Time) error {
	return nil
}

// ---------- harness ----------

type harness struct {
	srv      *httptest.Server
	sessions *testutil.Sessions
}

// newHarness wires the real router + notifymgmt over the fake repo. A nil box
// key leaves secret storage disabled, as on a deployment without
// RUNWISP_NOTIFY_SECRET_KEY.
func newHarness(t *testing.T, boxKey []byte) *harness {
	t.Helper()
	box, err := secretbox.New(boxKey)
	if err != nil {
		t.Fatal(err)
	}
	repo := &fakeRepo{notifiers: map[string]domain.Notifier{}, routes: map[string]domain.NotificationRoute{}}
	sessions := testutil.NewSessions(nil)
	cfg := config.APIConfig{}
	cfg.Auth = config.AuthConfig{CookieName: "runwisp_session"}
	mux, _ := router.New(router.Deps{
		Sessions:   sessions,
		NotifyMgmt: notifymgmt.New(repo, box, nil, timex.System()),
	}, cfg)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &harness{srv: srv, sessions: sessions}
}

func (h *harness) authedClient(t *testing.T, orgID string, perms ...string) *http.Client {
	t.Helper()
	sessID := "test-session-" + orgID + "-" + strings.Join(perms, ",")
	h.sessions.Put(core.Session{
		ID:          sessID,
		UserID:      "user-1",
		ActiveOrgID: orgID,
		Permissions: perms,
		ExpiresAt:   time.Now().Add(time.Hour),
	})
	jar, _ := cookiejar.New(nil)
	u, _ := url.Parse(h.srv.URL)
	jar.SetCookies(u, []*http.Cookie{{Name: "runwisp_session", Value: sessID, Path: "/"}})
	return &http.Client{Jar: jar}
}

// do sends body (nil = none) as JSON and decodes the response into out when
// out is non-nil. Returns the status code.
func do(t *testing.T, c *http.Client, method, u string, body, out any) int {
	t.Helper()
	var req *http.Request
	var err error
	if body != nil {
		b, _ := json.Marshal(body)
		req, err = http.NewRequest(method, u, strings.NewReader(string(b)))
		if req != nil {
			req.Header.Set("Content-Type", "application/json")
		}
	} else {
		req, err = http.NewRequest(method, u, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if out != nil && res.StatusCode < 300 {
		if err := json.NewDecoder(res.Body).Decode(out); err != nil {
			t.Fatalf("decode: %v", err)
		}
	}
	return res.StatusCode
}

// ---------- tests ----------

func TestNotifierAndRouteLifecycle(t *testing.T) {
	h := newHarness(t, nil)
	c := h.authedClient(t, "org-1", "notifications.*")
	base := h.srv.URL + "/api/v1/orgs/org-1"

	var created struct {
		Notifier struct {
			ID, Type, DisplayName string
			Enabled               bool
		} `json:"notifier"`
	}
	if got := do(t, c, "POST", base+"/notifiers", map[string]any{"type": "inapp", "enabled": true, "displayName": "Inbox"}, &created); got != http.StatusCreated {
		t.Fatalf("create notifier status = %d", got)
	}
	if created.Notifier.ID == "" || created.Notifier.Type != "inapp" || !created.Notifier.Enabled {
		t.Fatalf("notifier = %+v", created.Notifier)
	}
	nid := created.Notifier.ID

	var list struct {
		Notifiers []struct{ ID string } `json:"notifiers"`
	}
	if got := do(t, c, "GET", base+"/notifiers", nil, &list); got != http.StatusOK || len(list.Notifiers) != 1 {
		t.Fatalf("list notifiers: status %d, %+v", got, list)
	}

	if got := do(t, c, "PATCH", base+"/notifiers/"+nid, map[string]any{"type": "inapp", "enabled": false, "displayName": "Muted"}, &created); got != http.StatusOK {
		t.Fatalf("update notifier status = %d", got)
	}
	if created.Notifier.Enabled || created.Notifier.DisplayName != "Muted" {
		t.Fatalf("updated notifier = %+v", created.Notifier)
	}

	var route struct {
		Route struct {
			ID          string
			Kinds       []string
			NotifierIDs []string `json:"notifierIds"`
		} `json:"route"`
	}
	body := map[string]any{"enabled": true, "kinds": []string{"run.failed"}, "minSeverity": "error", "notifierIds": []string{nid}}
	if got := do(t, c, "POST", base+"/notification-routes", body, &route); got != http.StatusCreated {
		t.Fatalf("create route status = %d", got)
	}
	if route.Route.ID == "" || len(route.Route.NotifierIDs) != 1 || route.Route.NotifierIDs[0] != nid {
		t.Fatalf("route = %+v", route.Route)
	}
	var routes struct {
		Routes []struct{ ID string } `json:"routes"`
	}
	if got := do(t, c, "GET", base+"/notification-routes", nil, &routes); got != http.StatusOK || len(routes.Routes) != 1 {
		t.Fatalf("list routes: status %d, %+v", got, routes)
	}

	if got := do(t, c, "DELETE", base+"/notification-routes/"+route.Route.ID, nil, nil); got != http.StatusNoContent {
		t.Errorf("delete route status = %d", got)
	}
	if got := do(t, c, "DELETE", base+"/notifiers/"+nid, nil, nil); got != http.StatusNoContent {
		t.Errorf("delete notifier status = %d", got)
	}
	if got := do(t, c, "GET", base+"/notifiers/"+nid, nil, nil); got != http.StatusNotFound {
		t.Errorf("get deleted notifier status = %d, want 404", got)
	}
}

func TestNotifierSecretsAreWriteOnly(t *testing.T) {
	h := newHarness(t, []byte(strings.Repeat("k", 32)))
	c := h.authedClient(t, "org-1", "notifications.manage", "notifications.read")

	var created struct {
		Notifier struct {
			ID         string
			SecretKeys []string `json:"secretKeys"`
		} `json:"notifier"`
	}
	body := map[string]any{"type": "slack", "enabled": true, "secrets": map[string]string{"webhook_url": "https://hooks.example/secret"}}
	if got := do(t, c, "POST", h.srv.URL+"/api/v1/orgs/org-1/notifiers", body, &created); got != http.StatusCreated {
		t.Fatalf("create status = %d", got)
	}
	if len(created.Notifier.SecretKeys) != 1 || created.Notifier.SecretKeys[0] != "webhook_url" {
		t.Errorf("secretKeys = %v", created.Notifier.SecretKeys)
	}

	res, err := c.Get(h.srv.URL + "/api/v1/orgs/org-1/notifiers/" + created.Notifier.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if strings.Contains(string(raw), "hooks.example") {
		t.Errorf("secret leaked in GET response: %s", raw)
	}
}

func TestNotificationValidation(t *testing.T) {
	h := newHarness(t, nil)
	c := h.authedClient(t, "org-1", "notifications.*")
	base := h.srv.URL + "/api/v1/orgs/org-1"

	cases := []struct {
		name, path string
		body       map[string]any
		want       int
	}{
		{"unknown type", "/notifiers", map[string]any{"type": "pigeon", "enabled": true}, http.StatusUnprocessableEntity},
		{"missing required config", "/notifiers", map[string]any{"type": "sendmail", "enabled": true}, http.StatusUnprocessableEntity},
		{"secret without secret key", "/notifiers", map[string]any{"type": "slack", "enabled": true, "secrets": map[string]string{"webhook_url": "https://x"}}, http.StatusBadRequest},
		{"route with unknown kind", "/notification-routes", map[string]any{"enabled": true, "kinds": []string{"bogus"}, "notifierIds": []string{}}, http.StatusUnprocessableEntity},
		{"route with unknown notifier", "/notification-routes", map[string]any{"enabled": true, "notifierIds": []string{"nope"}}, http.StatusUnprocessableEntity},
		{"route with bad severity", "/notification-routes", map[string]any{"enabled": true, "minSeverity": "fatal", "notifierIds": []string{}}, http.StatusUnprocessableEntity},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := do(t, c, "POST", base+tc.path, tc.body, nil); got != tc.want {
				t.Errorf("status = %d, want %d", got, tc.want)
			}
		})
	}

	if got := do(t, c, "PATCH", base+"/notification-routes/missing", map[string]any{"enabled": true, "notifierIds": []string{}}, nil); got != http.StatusNotFound {
		t.Errorf("update missing route status = %d, want 404", got)
	}
}

func TestNotificationPermissions(t *testing.T) {
	h := newHarness(t, nil)
	reader := h.authedClient(t, "org-1", "notifications.read")
	base := h.srv.URL + "/api/v1/orgs/org-1"
	inapp := map[string]any{"type": "inapp", "enabled": true}

	if got := do(t, reader, "GET", base+"/notifiers", nil, nil); got != http.StatusOK {
		t.Errorf("reader list status = %d, want 200", got)
	}
	if got := do(t, reader, "POST", base+"/notifiers", inapp, nil); got != http.StatusForbidden {
		t.Errorf("reader create notifier status = %d, want 403", got)
	}
	if got := do(t, reader, "POST", base+"/notification-routes", map[string]any{"enabled": true, "notifierIds": []string{}}, nil); got != http.StatusForbidden {
		t.Errorf("reader create route status = %d, want 403", got)
	}

	none := h.authedClient(t, "org-1", "tasks.read")
	if got := do(t, none, "GET", base+"/notifiers", nil, nil); got != http.StatusForbidden {
		t.Errorf("no-permission list status = %d, want 403", got)
	}

	otherOrg := h.authedClient(t, "org-2", "*")
	if got := do(t, otherOrg, "POST", base+"/notifiers", inapp, nil); got != http.StatusForbidden {
		t.Errorf("other-org create status = %d, want 403", got)
	}

	if got := do(t, http.DefaultClient, "GET", base+"/notifiers", nil, nil); got != http.StatusUnauthorized {
		t.Errorf("anonymous list status = %d, want 401", got)
	}
}

// pageByID mirrors the id-order keyset pages of the real repo.
func pageByID[T any](all []T, id func(T) string, after string, limit int) []T {
	slices.SortFunc(all, func(a, b T) int { return strings.Compare(id(a), id(b)) })
	var out []T
	for _, v := range all {
		if id(v) > after && len(out) < limit {
			out = append(out, v)
		}
	}
	return out
}
func (f *fakeRepo) ListNotifierPage(ctx context.Context, after string, limit int) ([]domain.Notifier, error) {
	all, _ := f.ListNotifiers(ctx)
	return pageByID(all, func(n domain.Notifier) string { return n.ID }, after, limit), nil
}
func (f *fakeRepo) CountNotifiers(ctx context.Context, limit int) (int, error) {
	rows, err := f.ListNotifierPage(ctx, "", limit)
	return len(rows), err
}
func (f *fakeRepo) ListNotificationRoutePage(ctx context.Context, after string, limit int) ([]domain.NotificationRoute, error) {
	all, _ := f.ListNotificationRoutes(ctx)
	return pageByID(all, func(r domain.NotificationRoute) string { return r.ID }, after, limit), nil
}
func (f *fakeRepo) CountNotificationRoutes(ctx context.Context, limit int) (int, error) {
	rows, err := f.ListNotificationRoutePage(ctx, "", limit)
	return len(rows), err
}
