package authhandlers

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/auth/oidc"
	"github.com/runwisp/station-backend/internal/platform/config"
	authsvc "github.com/runwisp/station-backend/internal/services/api/auth"
)

// The flow cookie carries a sign-in attempt from start to callback. It is
// scoped to the callback's path, and SameSite=Lax still sends it on the
// provider's top-level redirect back.
const (
	oidcFlowCookie = "runwisp_oidc"
	oidcFlowPath   = "/api/v1/auth/oidc"
)

// OIDCStartInput is the query of GET /api/v1/auth/oidc/start.
type OIDCStartInput struct {
	Next   string `query:"next"   maxLength:"2048" doc:"Same-origin path to land on after sign-in; anything else lands on /"`
	Invite string `query:"invite" maxLength:"512"  doc:"Invite token, so an invite-only station creates the invited account"`
	Setup  string `query:"setup"  maxLength:"512"  doc:"Setup token from the link the station logs at boot, for the first account"`
}

// OIDCCallbackInput is what the provider sends the browser back with.
type OIDCCallbackInput struct {
	Code  string `query:"code"  maxLength:"4096"`
	State string `query:"state" maxLength:"512"`
	Error string `query:"error" maxLength:"256" doc:"Set by the provider when sign-in was refused or cancelled"`
	Flow  string `cookie:"runwisp_oidc"`
}

// OIDCRedirectOutput is a redirect, to the provider or back to the dashboard.
type OIDCRedirectOutput struct {
	Location  string        `header:"Location"`
	SetCookie []http.Cookie `header:"Set-Cookie"`
}

// RegisterOIDC mounts the single sign-on endpoints. Both answer with a
// redirect, never JSON: the browser navigates to them.
func RegisterOIDC(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID:   "auth-oidc-start",
		Method:        http.MethodGet,
		Path:          oidcFlowPath + "/start",
		Summary:       "Start single sign-on",
		Description:   "Redirect to the configured OpenID Connect provider. Started from a signed-in session, it may link that account, the only way the installation operator's is linked. Failures redirect to /login?oidc_error=<code>.",
		Tags:          []string{"auth"},
		DefaultStatus: http.StatusFound,
		Metadata:      map[string]any{middleware.MetaPublic: true},
	}, func(ctx context.Context, in *OIDCStartInput) (*OIDCRedirectOutput, error) {
		var link string
		if sess, ok := middleware.SessionFromContext(ctx); ok && !sess.APIToken {
			link = sess.UserID
		}
		authURL, flow, err := deps.Service.StartOIDC(ctx, requestOrigin(ctx), in.Next, in.Invite, in.Setup, link)
		switch {
		case errors.Is(err, authsvc.ErrOIDCDisabled):
			return nil, huma.Error404NotFound("Single sign-on isn't set up on this station.")
		case errors.Is(err, authsvc.ErrOIDCNeedsLicense):
			return loginWithError("license"), nil
		case err != nil:
			return loginWithError(oidcErrorCode(err)), nil
		}
		return &OIDCRedirectOutput{
			Location:  authURL,
			SetCookie: []http.Cookie{flowCookie(ctx, deps.Cfg, flow, int(oidc.FlowTTL.Seconds()))},
		}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "auth-oidc-callback",
		Method:        http.MethodGet,
		Path:          authsvc.OIDCCallbackPath,
		Summary:       "Finish single sign-on",
		Description:   "The provider's redirect target. Signs in (linking or, where signup allows, creating the account) and redirects to the path given to start; failures redirect to /login?oidc_error=<code>.",
		Tags:          []string{"auth"},
		DefaultStatus: http.StatusFound,
		Metadata:      map[string]any{middleware.MetaPublic: true},
	}, func(ctx context.Context, in *OIDCCallbackInput) (*OIDCRedirectOutput, error) {
		// The attempt is single-use whatever happens.
		spent := flowCookie(ctx, deps.Cfg, "", -1)
		if in.Error != "" {
			out := loginWithError("denied")
			out.SetCookie = append(out.SetCookie, spent)
			return out, nil
		}
		ip, ua := remoteContext(ctx)
		res, err := deps.Service.FinishOIDC(ctx, in.Flow, in.State, in.Code, ip, ua)
		if err != nil {
			out := loginWithError(oidcErrorCode(err))
			out.SetCookie = append(out.SetCookie, spent)
			return out, nil
		}
		return &OIDCRedirectOutput{
			Location:  res.Next,
			SetCookie: []http.Cookie{spent, sessionCookie(ctx, deps.Cfg, res.SessionID)},
		}, nil
	})
}

func flowCookie(ctx context.Context, cfg config.AuthConfig, value string, maxAge int) http.Cookie {
	return http.Cookie{
		Name:     oidcFlowCookie,
		Value:    value,
		Path:     oidcFlowPath,
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   cfg.SecureCookie(requestHTTPS(ctx)),
		SameSite: http.SameSiteLaxMode,
	}
}

// oidcNeedsLicenseMessage answers a password sign-in refused while an
// enterprise provider is paused (see authsvc.ErrOIDCNeedsLicense).
const oidcNeedsLicenseMessage = "Single sign-on with this provider needs a license key (https://runwisp.com/licensing). Until the station's operator adds one, only they can sign in, with a password."

func loginWithError(code string) *OIDCRedirectOutput {
	return &OIDCRedirectOutput{Location: "/login?oidc_error=" + url.QueryEscape(code)}
}

// oidcErrorCode is the reason the login page shows. Protocol failures (state,
// nonce, signature) all read "failed": the details are in the station's log.
func oidcErrorCode(err error) string {
	switch {
	case errors.Is(err, oidc.ErrEmailUnverified):
		return "email_unverified"
	case errors.Is(err, oidc.ErrDomainNotAllowed):
		return "domain"
	case errors.Is(err, oidc.ErrUnavailable):
		return "unavailable"
	case errors.Is(err, authsvc.ErrSetupRequired):
		return "setup"
	case errors.Is(err, authsvc.ErrSignupDisabled), errors.Is(err, authsvc.ErrSignupInviteOnly):
		return "signup"
	case errors.Is(err, authsvc.ErrOIDCAccountConflict):
		return "conflict"
	case errors.Is(err, authsvc.ErrOIDCOperatorLink):
		return "operator"
	case errors.Is(err, authsvc.ErrOIDCNeedsLicense):
		return "license"
	default:
		return "failed"
	}
}
