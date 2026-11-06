package taskshandlers_test

import (
	"net/http"
	"testing"
)

// TestOrgRetention: an org starts on the station defaults, a manager can
// override either knob (an omitted one resets), a reader can't, and negative
// values are rejected.
func TestOrgRetention(t *testing.T) {
	h := newHarness(t)
	url := h.srv.URL + "/api/v1/orgs/org-1/settings/retention"
	manager := h.authedClient(t, "org-1", "org.read", "org.manage")
	reader := h.authedClient(t, "org-1", "org.read")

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
	do(t, manager, http.MethodPut, url, `{"auditDays":30}`)
	if b := get(); b.Runs != nil || b.AuditDays == nil || *b.AuditDays != 30 {
		t.Errorf("after partial PUT = %+v, want runs inherited, auditDays 30", b)
	}
}
