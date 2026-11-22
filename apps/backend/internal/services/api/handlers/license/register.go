// Package licensehandlers exposes the installation's license and machine
// meter, and the operator's instance overview.
package licensehandlers

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/services/api/instancemgmt"
)

// Deps is what the license endpoint needs.
type Deps struct {
	License core.License
	// Operator returns the user id of the installation operator (the account
	// that claimed the setup), the only one shown the machine counts.
	Operator func(ctx context.Context) (string, error)
	// Instance, LiveMachines and Settings back GET /api/v1/instance; nil
	// Instance answers it with 503.
	Instance     *instancemgmt.Service
	LiveMachines core.LiveMachineLister
	Settings     InstanceSettings
}

// LicenseInput has no parameters.
type LicenseInput struct{}

// LicenseOutput is the installation's license and where its meter stands.
type LicenseOutput struct {
	Body struct {
		Kind              string     `json:"kind" enum:"community,pro,trial,noncommercial,enterprise,early_access" doc:"community when no valid key is set"`
		Licensee          string     `json:"licensee,omitempty"`
		ExpiresAt         *time.Time `json:"expiresAt,omitempty" doc:"when the license expires; absent on Community"`
		EarlyAccessEndsAt *time.Time `json:"earlyAccessEndsAt,omitempty" doc:"when an Early Access key stops working on this release; updating to a newer Early Access release moves it. Absent unless kind is early_access"`
		Limit             *int       `json:"limit,omitempty" doc:"machines the license is sized for, 0 for unlimited; only for the installation operator"`
		Machines          *int       `json:"machines,omitempty" doc:"95th percentile of hourly connected daemons over the last 30 days, across every org; only for the installation operator"`
		ConnectedNow      *int       `json:"connectedNow,omitempty" doc:"daemons connected right now across every org, one per connection; only for the installation operator"`
		Over              bool       `json:"over" doc:"more machines are connected than the license is sized for; only a notice, nothing is refused"`
		Users             *int       `json:"users,omitempty" doc:"accounts on the station; only for the installation operator"`
		LeaseUntil        *time.Time `json:"leaseUntil,omitempty" doc:"when the license lease runs out unless renewed; only for the installation operator"`
		RenewError        string     `json:"renewError,omitempty" doc:"why the last lease renewal failed; only for the installation operator"`
	}
}

// Register mounts GET /api/v1/license.
func Register(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "license-get",
		Method:      http.MethodGet,
		Path:        "/api/v1/license",
		Summary:     "Get the license",
		Description: "The installation's license and its machine and user meters. Machines and people are never limited; a license unlocks the licensed features and says how many machines it is sized for. The counts span every org, so only the installation operator sees them.",
		Tags:        []string{"license"},
		Metadata: map[string]any{
			middleware.MetaRequireActiveOrg: true,
			middleware.MetaPermissions:      []string{"org.manage.settings"},
		},
	}, func(ctx context.Context, _ *LicenseInput) (*LicenseOutput, error) {
		st := deps.License.Status()
		out := &LicenseOutput{}
		b := &out.Body
		b.Kind, b.Licensee, b.ExpiresAt, b.EarlyAccessEndsAt = st.Kind, st.Licensee, st.ExpiresAt, st.EarlyAccessEndsAt
		b.Over = st.Over()
		if isOperator(ctx, deps.Operator) {
			b.Limit, b.Machines, b.Users = &st.Limit, &st.Machines, &st.Users
			b.LeaseUntil, b.RenewError = st.LeaseUntil, st.RenewError
			if deps.LiveMachines != nil {
				n := len(deps.LiveMachines.LiveMachines())
				b.ConnectedNow = &n
			}
		}
		return out, nil
	})
	registerInstance(api, deps)
	registerKey(api, deps)
}

func isOperator(ctx context.Context, operator func(context.Context) (string, error)) bool {
	sess, ok := middleware.SessionFromContext(ctx)
	if !ok || sess.APIToken || operator == nil {
		return false
	}
	op, err := operator(ctx)
	return err == nil && op != "" && op == sess.UserID
}
