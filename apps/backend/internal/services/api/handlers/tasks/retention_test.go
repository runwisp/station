package taskshandlers_test

import (
	"net/http"
	"testing"
)

// TestOrgRetention: an org starts on the station defaults, a manager can
// override either knob (an omitted one resets), a reader can't, and negative
// values are rejected. Audit retention only lengthens the station default
// (90 days here), and changing it needs org.manage.audit.
func TestOrgRetention(t *testing.T) {
	h := newHarness(t)
	url := h.srv.URL + "/api/v1/orgs/org-1/settings/retention"
	manager := h.authedClient(t, "org-1", "org.read", "org.manage")
	reader := h.authedClient(t, "org-1", "org.read")
	settings := h.authedClient(t, "org-1", "org.read", "org.manage.settings")

	type body struct {
		Runs      *int
		AuditDays *int
	}
	get := func() body {
		var b body
		decode(t, do(t, reader, http.MethodGet, url, ""), &b)
		return b
	}
	if b := get(); b.Runs != nil || b.AuditDays != nil {
		t.Fatalf("initial = %+v, want both inherited", b)
	}
	if res := do(t, reader, http.MethodPut, url, `{"runs":5}`); res.StatusCode != http.StatusForbidden {
		t.Errorf("reader PUT = %d, want 403", res.StatusCode)
	}
	if res := do(t, manager, http.MethodPut, url, `{"runs":-1}`); res.StatusCode != http.StatusUnprocessableEntity {
		t.Errorf("negative PUT = %d, want 422", res.StatusCode)
	}
	if res := do(t, manager, http.MethodPut, url, `{"runs":5,"auditDays":0}`); res.StatusCode != http.StatusOK {
		t.Fatalf("PUT = %d", res.StatusCode)
	}
	if b := get(); b.Runs == nil || *b.Runs != 5 || b.AuditDays == nil || *b.AuditDays != 0 {
		t.Errorf("after PUT = %+v, want runs 5, auditDays 0", b)
	}
	if res := do(t, manager, http.MethodPut, url, `{"auditDays":30}`); res.StatusCode != http.StatusUnprocessableEntity {
		t.Errorf("auditDays below the station default = %d, want 422", res.StatusCode)
	}
	if res := do(t, manager, http.MethodPut, url, `{"auditDays":120}`); res.StatusCode != http.StatusOK {
		t.Fatalf("auditDays 120 = %d", res.StatusCode)
	}
	if b := get(); b.Runs != nil || b.AuditDays == nil || *b.AuditDays != 120 {
		t.Errorf("after partial PUT = %+v, want runs inherited, auditDays 120", b)
	}
	// Without the audit log's permission: runs change, audit retention doesn't.
	if res := do(t, settings, http.MethodPut, url, `{"runs":7,"auditDays":120}`); res.StatusCode != http.StatusOK {
		t.Errorf("settings-only PUT keeping auditDays = %d, want 200", res.StatusCode)
	}
	if res := do(t, settings, http.MethodPut, url, `{"runs":7}`); res.StatusCode != http.StatusForbidden {
		t.Errorf("settings-only PUT resetting auditDays = %d, want 403", res.StatusCode)
	}
}
