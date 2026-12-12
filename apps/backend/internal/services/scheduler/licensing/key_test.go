package licensing

import (
	"testing"

	"github.com/runwisp/station-backend/internal/core"
)

// TestKindsUnlockGrants catches a licensed kind missing from core's kind →
// grants table, which would leave its holders with nothing unlocked.
func TestKindsUnlockGrants(t *testing.T) {
	for _, k := range []string{KindPro, KindTrial, KindNonCommercial, KindEnterprise, KindEarlyAccess, KindPioneer} {
		if !(core.LicenseStatus{Kind: k}).Has(core.GrantAuditLog) {
			t.Errorf("kind %q unlocks nothing; list it in core's kindGrants", k)
		}
	}
}
