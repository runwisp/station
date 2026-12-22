package audithandlers_test

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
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

// The export needs org.manage, streams every page past the list's page size,
// applies the filters, carries the actor IP and defuses spreadsheet formulas.
func TestExportAuditEventsCSV(t *testing.T) {
	events := &repo{}
	// e299 (newest) .. e000; every third one is a member action.
	for i := 299; i >= 0; i-- {
		action := "task.update"
		if i%3 == 0 {
			action = "member.update"
		}
		events.events = append(events.events, domain.AuditEvent{
			ID: fmt.Sprintf("e%03d", i), At: time.Unix(int64(i), 0), ActorKind: domain.AuditActorUser,
			ActorUserID: "u1", ActorIP: "203.0.113.9",
			AuditEntry: domain.AuditEntry{Action: action, TargetKind: "task", TargetID: "t1;=1", TargetName: "=HYPERLINK(1)"},
		})
	}
	cfg := config.APIConfig{}
	cfg.Auth = config.AuthConfig{CookieName: testutil.SessionCookie}
	mux, _ := router.New(router.Deps{
		Sessions: testutil.NewSessions(map[string]core.Session{
			"owner":  {ID: "owner", UserID: "u1", ActiveOrgID: "org-1", Permissions: []string{"org.manage"}},
			"reader": {ID: "reader", UserID: "u2", ActiveOrgID: "org-1", Permissions: []string{"org.read"}},
		}),
		Audit: auditlog.New(events, pro, 0, timex.System(), nil),
	}, cfg)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	get := func(sess, query string) (*http.Response, [][]string) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/v1/orgs/org-1/audit-events/export"+query, nil)
		req.AddCookie(&http.Cookie{Name: testutil.SessionCookie, Value: sess})
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		rows, _ := csv.NewReader(bytes.NewReader(raw)).ReadAll()
		// Every field quoted: Excel splits a bare one at ";" in some locales.
		if len(rows) > 1 && !bytes.Contains(raw, []byte(`,"t1;=1",`)) {
			t.Fatalf("details field not quoted:\n%s", raw[:min(len(raw), 400)])
		}
		return res, rows
	}

	if res, _ := get("reader", ""); res.StatusCode != http.StatusForbidden {
		t.Fatalf("without org.manage: %d, want 403", res.StatusCode)
	}
	res, rows := get("owner", "")
	if res.StatusCode != http.StatusOK || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/csv") ||
		!strings.Contains(res.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("status %d, headers %v", res.StatusCode, res.Header)
	}
	if len(rows) != 301 || rows[0][4] != "actor_ip" {
		t.Fatalf("rows = %d, header %v; want 300 events + header", len(rows), rows[0])
	}
	if first := rows[1]; first[4] != "203.0.113.9" || first[8] != "'=HYPERLINK(1)" || first[5] != "task.update" {
		t.Fatalf("first row = %v", first)
	}
	if _, rows := get("owner", "?action=member."); len(rows) != 101 {
		t.Fatalf("filtered rows = %d, want 100 + header", len(rows))
	}
}
