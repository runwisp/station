package authhandlers

import (
	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/platform/config"
	authsvc "github.com/runwisp/station-backend/internal/services/api/auth"
)

// Deps is the bundle of collaborators every handler needs.
type Deps struct {
	Service *authsvc.Service
	Cfg     config.AuthConfig
	// Instance is the station part of /me's instance block (HasPassword is
	// filled per request).
	Instance InstanceDTO
	// License names the licensee in /me's instance block and says whether one
	// is in force; nil has none.
	License core.License
	// PublicURL resolves the station's public origin; nil leaves it empty.
	PublicURL func() string
	// LatestVersion is a newer Station release, for the dashboard footer;
	// nil reports none.
	LatestVersion func() string
}

// instance is /me's instance block as of now: the licensee can change when a
// key expires, and the public origin when the operator signs in elsewhere.
func (d Deps) instance() InstanceDTO {
	inst := d.Instance
	inst.Grants = []core.Grant{}
	if d.License != nil {
		st := d.License.Status()
		inst.Licensee, inst.Licensed = st.Licensee, st.Licensed()
		inst.Grants = append(inst.Grants, st.Grants()...)
	}
	if d.PublicURL != nil {
		inst.PublicURL = d.PublicURL()
	}
	if d.LatestVersion != nil {
		inst.LatestVersion = d.LatestVersion()
	}
	return inst
}

// Register mounts every auth + /me endpoint.
func Register(api huma.API, deps Deps) {
	RegisterConfig(api, deps)
	RegisterSignup(api, deps)
	RegisterLogin(api, deps)
	RegisterLogout(api, deps)
	RegisterMe(api, deps)
	RegisterMyOrgs(api, deps)
	RegisterUpdateMe(api, deps)
	RegisterChangePassword(api, deps)
	RegisterTwoFactor(api, deps)
	RegisterSetActiveOrg(api, deps)
	RegisterForgotPassword(api, deps)
	RegisterResendVerification(api, deps)
	RegisterResetPassword(api, deps)
	RegisterVerifyEmail(api, deps)
	RegisterOIDC(api, deps)
}
