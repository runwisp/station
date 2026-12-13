package auditlog

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/config"
	"github.com/runwisp/station-backend/internal/platform/httpx"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

type purgeRepo struct {
	Repo
	org         domain.OrgRetention
	purgeBefore time.Time
	last        domain.AuditEvent
}

func (r *purgeRepo) GetOrgRetention(context.Context) (domain.OrgRetention, error) { return r.org, nil }

func (r *purgeRepo) InsertAuditEvent(_ context.Context, e domain.AuditEvent, purgeBefore time.Time) error {
	r.purgeBefore, r.last = purgeBefore, e
	return nil
}

func (r *purgeRepo) Open(context.Context, string) (Repo, func(), error) { return r, func() {}, nil }

// kindLicense is a license of one kind.
type kindLicense struct {
	core.License
	kind string
}

func (l kindLicense) Status() core.LicenseStatus { return core.LicenseStatus{Kind: l.kind} }

var pro = kindLicense{kind: "pro"}

// Without a license in force nothing is recorded and List refuses.
func TestUnlicensedRecordsNothing(t *testing.T) {
	for _, lic := range []core.License{nil, kindLicense{kind: "community"}} {
		repo := &purgeRepo{}
		svc := New(repo, lic, 0, timex.System(), nil)
		svc.Record(context.Background(), "org-1", domain.AuditEntry{Action: "x"})
		if repo.last.Action != "" {
			t.Fatalf("%v: recorded %+v", lic, repo.last)
		}
		if _, _, err := svc.List(context.Background(), "org-1", domain.AuditEventFilter{}); !errors.Is(err, ErrUnlicensed) {
			t.Fatalf("%v: List err = %v", lic, err)
		}
	}
}

// The org's audit retention beats the station default only where it is
// longer, so an org can't purge its own trail; 0 keeps everything.
func TestRecordPurgesByOrgRetention(t *testing.T) {
	now := time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC)
	days := func(n int) *int { return &n }
	for _, tc := range []struct {
		org  *int
		want time.Time
	}{
		{nil, now.Add(-90 * 24 * time.Hour)},
		{days(2), now.Add(-90 * 24 * time.Hour)},
		{days(120), now.Add(-120 * 24 * time.Hour)},
		{days(0), time.Time{}},
	} {
		repo := &purgeRepo{org: domain.OrgRetention{AuditDays: tc.org}}
		New(repo, pro, 90*24*time.Hour, timex.NewFakeAt(now), nil).Record(context.Background(), "org-1", domain.AuditEntry{Action: "x"})
		if !repo.purgeBefore.Equal(tc.want) {
			t.Errorf("org %v: purgeBefore = %v, want %v", tc.org, repo.purgeBefore, tc.want)
		}
	}
}

type oneSession struct{ core.SessionStore }

func (oneSession) Lookup(context.Context, string) (core.Session, bool, error) {
	return core.Session{ID: "s", UserID: "u1"}, true, nil
}

// A user's change records the request's client IP; a system one doesn't.
func TestRecordKeepsTheClientIP(t *testing.T) {
	repo := &purgeRepo{}
	svc := New(repo, pro, 0, timex.System(), nil)
	handler := middleware.Auth(oneSession{}, config.AuthConfig{CookieName: "s"})(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		svc.Record(httpx.WithClientIP(r.Context(), "198.51.100.4"), "org-1", domain.AuditEntry{Action: "x"})
	}))
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.AddCookie(&http.Cookie{Name: "s", Value: "s"})
	handler.ServeHTTP(httptest.NewRecorder(), req)
	if repo.last.ActorIP != "198.51.100.4" || repo.last.ActorUserID != "u1" {
		t.Fatalf("user event = %+v", repo.last)
	}
	svc.Record(httpx.WithClientIP(context.Background(), "198.51.100.4"), "org-1", domain.AuditEntry{Action: "x"})
	if repo.last.ActorIP != "" {
		t.Fatalf("system event IP = %q", repo.last.ActorIP)
	}
}
