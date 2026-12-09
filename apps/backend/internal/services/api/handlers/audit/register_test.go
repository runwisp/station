package audithandlers_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/testutil"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/config"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/services/api/auditlog"
	"github.com/runwisp/station-backend/internal/services/api/router"
)

type kindLicense struct {
	core.License
	kind string
}

func (l kindLicense) Status() core.LicenseStatus { return core.LicenseStatus{Kind: l.kind} }

var pro = kindLicense{kind: "pro"}

// repo serves events newest first, honoring the cursor and limit.
type repo struct{ events []domain.AuditEvent }

func (r *repo) InsertAuditEvent(context.Context, domain.AuditEvent, time.Time) error { return nil }

func (r *repo) GetOrgRetention(context.Context) (domain.OrgRetention, error) {
	return domain.OrgRetention{}, nil
}

func (r *repo) ListAuditEvents(_ context.Context, f domain.AuditEventFilter) ([]domain.AuditEvent, error) {
	out := []domain.AuditEvent{}
	for _, e := range r.events {
		if (f.Before == "" || e.ID < f.Before) && strings.HasPrefix(e.Action, f.ActionPrefix) &&
			(len(f.TargetIDs) == 0 || slices.Contains(f.TargetIDs, e.TargetID)) && len(out) < f.Limit {
			out = append(out, e)
		}
	}
	return out, nil
}

func (r *repo) Open(context.Context, string) (auditlog.Repo, func(), error) { return r, func() {}, nil }

func TestListAuditEventsPermissionAndPages(t *testing.T) {
	events := &repo{}
	for i, id := range []string{"e3", "e2", "e1"} {
		events.events = append(events.events, domain.AuditEvent{ID: id, ActorKind: domain.AuditActorUser, ActorUserID: "u1",
			AuditEntry: domain.AuditEntry{Action: "task.update", TargetKind: "task", TargetID: []string{"t1", "t2", "t3"}[i]}})
	}
	cfg := config.APIConfig{}
	cfg.Auth = config.AuthConfig{CookieName: "s"}
	mux, _ := router.New(router.Deps{
		Sessions: testutil.NewSessions(map[string]core.Session{
			"owner":  {ID: "owner", UserID: "u1", ActiveOrgID: "org-1", Permissions: []string{"org.manage"}},
			"reader": {ID: "reader", UserID: "u2", ActiveOrgID: "org-1", Permissions: []string{"org.read", "tasks.*"}},
		}),
		Audit: auditlog.New(events, pro, 0, timex.System(), nil),
	}, cfg)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	get := func(sess, query string) (int, map[string]any) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/v1/orgs/org-1/audit-events"+query, nil)
		req.AddCookie(&http.Cookie{Name: "s", Value: sess})
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var body map[string]any
		_ = json.NewDecoder(res.Body).Decode(&body)
		return res.StatusCode, body
	}

	if code, _ := get("reader", ""); code != http.StatusForbidden {
		t.Fatalf("without org.manage: status %d, want 403", code)
	}
	code, page := get("owner", "?limit=2")
	if code != http.StatusOK || page["nextCursor"] != "e2" || len(page["events"].([]any)) != 2 {
		t.Fatalf("first page: %d %v", code, page)
	}
	code, page = get("owner", "?limit=2&after=e2")
	evs := page["events"].([]any)
	if code != http.StatusOK || page["nextCursor"] != nil || len(evs) != 1 ||
		evs[0].(map[string]any)["id"] != "e1" {
		t.Fatalf("last page: %d %v", code, page)
	}

	// targetId repeats, any of them matching.
	code, page = get("owner", "?targetId=t1&targetId=t3")
	evs = page["events"].([]any)
	if code != http.StatusOK || len(evs) != 2 || evs[0].(map[string]any)["id"] != "e3" || evs[1].(map[string]any)["id"] != "e1" {
		t.Fatalf("several targets: %d %v", code, page)
	}
}
