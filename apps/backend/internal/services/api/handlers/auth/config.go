package authhandlers

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/auth/middleware"
)

// AuthConfigInput has no parameters.
type AuthConfigInput struct{}

// AuthConfigOutput is what the dashboard's login, signup and forgot-password
// pages need to know about the instance before anyone signs in. It carries
// no secrets: the setup token itself is only ever in the station's log.
type AuthConfigOutput struct {
	Body struct {
		EmailEnabled             bool           `json:"emailEnabled"             doc:"Email delivery is configured (password reset and verification links can be sent)"`
		SignupMode               string         `json:"signupMode"               enum:"open,invite-only,disabled" doc:"Who may sign up"`
		RequireEmailVerification bool           `json:"requireEmailVerification" doc:"New accounts must verify their email before signing in"`
		NeedsSetup               bool           `json:"needsSetup"               doc:"No account exists yet; the first one needs the setup link from the station's log"`
		OIDC                     AuthConfigOIDC `json:"oidc"                     doc:"Single sign-on (OpenID Connect)"`
		PasswordLogin            bool           `json:"passwordLogin"            doc:"Password sign-in and signup are offered; false when only single sign-on is allowed. True while oidc.needsLicense, so the operator can sign in"`
	}
}

// AuthConfigOIDC is the single sign-on part of AuthConfigOutput.
type AuthConfigOIDC struct {
	Enabled      bool   `json:"enabled" doc:"Single sign-on is configured (GET /api/v1/auth/oidc/start)"`
	Name         string `json:"name"    doc:"Label for the sign-in button: Sign in with <name>"`
	NeedsLicense bool   `json:"needsLicense" doc:"The provider is an enterprise identity provider and no license key is in force: sign-in through it is paused, and only the installation operator may sign in with a password"`
}

// RegisterConfig mounts GET /api/v1/auth/config.
func RegisterConfig(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "auth-config",
		Method:      http.MethodGet,
		Path:        "/api/v1/auth/config",
		Summary:     "Get public auth settings",
		Description: "The instance's signup and email settings, for the sign-in and sign-up pages.",
		Tags:        []string{"auth"},
		Metadata:    map[string]any{middleware.MetaPublic: true},
	}, func(ctx context.Context, _ *AuthConfigInput) (*AuthConfigOutput, error) {
		access := deps.Service.Access()
		needsSetup, err := deps.Service.NeedsSetup(ctx)
		if err != nil {
			return nil, err
		}
		out := &AuthConfigOutput{}
		out.Body.EmailEnabled = access.SMTPEnabled
		out.Body.SignupMode = string(access.SignupMode)
		out.Body.RequireEmailVerification = access.RequireEmailVerification
		out.Body.NeedsSetup = needsSetup
		sso := deps.Service.OIDCInfo(ctx)
		out.Body.OIDC.Enabled = sso.Enabled
		out.Body.OIDC.Name = sso.Name
		out.Body.OIDC.NeedsLicense = sso.NeedsLicense
		out.Body.PasswordLogin = sso.PasswordLogin
		return out, nil
	})
}
