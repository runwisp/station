package core_test

import (
	"testing"

	"github.com/runwisp/station-backend/internal/core"
)

// TestLicenseGrants pins what each license kind unlocks: Community (or none)
// nothing, every licensed kind each Grant.
func TestLicenseGrants(t *testing.T) {
	grants := []core.Grant{core.GrantAuditLog, core.GrantCustomRoles, core.GrantMemberPermissions, core.GrantEnterpriseSSO}
	cases := []struct {
		kind string
		want bool
	}{
		{"", false},
		{"community", false},
		{"unknown", false},
		{"early_access", true},
		{"noncommercial", true},
		{"trial", true},
		{"pro", true},
		{"enterprise", true},
		{"pioneer", true},
	}
	for _, c := range cases {
		st := core.LicenseStatus{Kind: c.kind}
		for _, g := range grants {
			if got := st.Has(g); got != c.want {
				t.Errorf("Kind %q: Has(%s) = %v, want %v", c.kind, g, got, c.want)
			}
		}
	}
}
