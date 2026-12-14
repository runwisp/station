package authhandlers

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	authsvc "github.com/runwisp/station-backend/internal/services/api/auth"
)

// RegisterSignup mounts POST /api/v1/auth/signup.
func RegisterSignup(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "auth-signup",
		Method:      http.MethodPost,
		Path:        "/api/v1/auth/signup",
		Summary:     "Sign up",
		Description: "Create a new user. When email verification is required, dispatch a verification email and start no session; otherwise start a session. When email verification is required, an address that already has an account gets the same response and its owner is emailed a note instead; otherwise it gets 409.",
		Tags:        []string{"auth"},
		Metadata:    map[string]any{middleware.MetaPublic: true},
	}, func(ctx context.Context, in *SignupInput) (*SignupOutput, error) {
		ip, ua := remoteContext(ctx)

		res, err := deps.Service.Signup(ctx, in.Body.Email, in.Body.Password, in.Body.Name, ip, ua, in.Body.InviteToken, in.Body.SetupToken)
		switch {
		case errors.Is(err, authsvc.ErrPasswordTooLong):
			// maxLength counts characters; bcrypt's limit is 72 bytes.
			return nil, huma.Error422UnprocessableEntity("Passwords can be at most 72 bytes long.")
		case errors.Is(err, authsvc.ErrOIDCNeedsLicense):
			return nil, huma.Error403Forbidden(oidcNeedsLicenseMessage)
		case errors.Is(err, authsvc.ErrPasswordLoginDisabled):
			return nil, huma.Error403Forbidden("Password sign-up is turned off. Use single sign-on.")
		case errors.Is(err, authsvc.ErrEmailTaken):
			return nil, huma.Error409Conflict("An account with this email already exists. Sign in instead.")
		case errors.Is(err, authsvc.ErrSetupRequired) && in.Body.SetupToken != "":
			return nil, huma.Error403Forbidden("This setup link isn't this station's current one. Run docker compose logs station | grep setup= to find the current one.")
		case errors.Is(err, authsvc.ErrSetupRequired):
			return nil, huma.Error403Forbidden("The first account needs the setup link from the station's log.")
		case errors.Is(err, authsvc.ErrSetupDone):
			return nil, huma.Error409Conflict("This station's first account already exists. Sign in instead.")
		case errors.Is(err, authsvc.ErrSignupDisabled):
			return nil, huma.Error403Forbidden("Sign-up is turned off on this station.")
		case errors.Is(err, authsvc.ErrSignupInviteOnly):
			return nil, huma.Error403Forbidden("Sign-up on this station needs an invite.")
		case errors.Is(err, authsvc.ErrEmailDeliveryFailed):
			// The account exists by now (a new one, or the address's own),
			// so the way on is signing in once mail works. Not skipped for
			// the first owner: an address nothing proved must not read as
			// verified (see Signup).
			return nil, huma.Error502BadGateway("Your account was created, but the verification email couldn't be sent. Fix the station's SMTP settings, then sign in.")
		case err != nil:
			return nil, err
		}

		out := &SignupOutput{}
		if res.SessionID != "" {
			out.SetCookie = []http.Cookie{sessionCookie(ctx, deps.Cfg, res.SessionID)}
		}
		out.Body.User = userToDTO(res.User)
		out.Body.EmailVerificationRequired = res.EmailVerificationRequired
		return out, nil
	})
}
