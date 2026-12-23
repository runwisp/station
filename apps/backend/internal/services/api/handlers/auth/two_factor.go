package authhandlers

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/auth/password"
	authsvc "github.com/runwisp/station-backend/internal/services/api/auth"
)

const twoFactorPath = "/api/v1/me/two-factor"

// TwoFactorOutput is GET /api/v1/me/two-factor.
type TwoFactorOutput struct {
	Body struct {
		Enabled           bool `json:"enabled"           doc:"Password sign-in asks for a code"`
		RecoveryCodesLeft int  `json:"recoveryCodesLeft" doc:"Unused recovery codes; 0 while two-factor sign-in is off"`
	}
}

// ConfirmPasswordInput carries the caller's password as fresh proof of who
// they are.
type ConfirmPasswordInput struct {
	Body struct {
		Password string `json:"password" minLength:"1" doc:"The caller's current password"`
	}
}

// TwoFactorSetupOutput is what the user adds to their authenticator app.
type TwoFactorSetupOutput struct {
	Body struct {
		SetupToken string `json:"setupToken" doc:"Send back with the first code to turn two-factor sign-in on; valid for 10 minutes"`
		Secret     string `json:"secret"     doc:"The secret in base32, for typing in by hand"`
		URI        string `json:"uri"        doc:"otpauth:// link for a QR code"`
	}
}

// EnableTwoFactorInput is the JSON body for POST /api/v1/me/two-factor.
type EnableTwoFactorInput struct {
	Body struct {
		SetupToken string `json:"setupToken" minLength:"1" maxLength:"1024"`
		Code       string `json:"code"       minLength:"1" maxLength:"64" doc:"The authenticator app's current code"`
	}
}

// RecoveryCodesOutput lists new recovery codes, the only time they are shown.
type RecoveryCodesOutput struct {
	Body struct {
		RecoveryCodes []string `json:"recoveryCodes" doc:"One-time codes that sign in without the authenticator app; never shown again"`
	}
}

func recoveryCodesOutput(codes []string) *RecoveryCodesOutput {
	out := &RecoveryCodesOutput{}
	out.Body.RecoveryCodes = codes
	return out
}

// RegisterTwoFactor mounts the /api/v1/me/two-factor endpoints.
func RegisterTwoFactor(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "me-two-factor",
		Method:      http.MethodGet,
		Path:        twoFactorPath,
		Summary:     "Get my two-factor sign-in",
		Tags:        []string{"me"},
	}, func(ctx context.Context, _ *struct{}) (*TwoFactorOutput, error) {
		sess, err := middleware.RequireSession(ctx)
		if err != nil {
			return nil, err
		}
		out := &TwoFactorOutput{}
		out.Body.Enabled, out.Body.RecoveryCodesLeft, err = deps.Service.TwoFactor(ctx, sess.UserID)
		return out, err
	})

	huma.Register(api, huma.Operation{
		OperationID: "me-two-factor-setup",
		Method:      http.MethodPost,
		Path:        twoFactorPath + "/setup",
		Summary:     "Start two-factor setup",
		Description: "Check the caller's password and return a new authenticator secret. Nothing changes until a code from it is sent to POST /api/v1/me/two-factor.",
		Tags:        []string{"me"},
	}, func(ctx context.Context, in *ConfirmPasswordInput) (*TwoFactorSetupOutput, error) {
		sess, err := middleware.RequireSession(ctx)
		if err != nil {
			return nil, err
		}
		setup, err := deps.Service.StartTwoFactor(ctx, sess, in.Body.Password)
		if err != nil {
			return nil, twoFactorError(err)
		}
		out := &TwoFactorSetupOutput{}
		out.Body.SetupToken, out.Body.Secret, out.Body.URI = setup.Token, setup.Secret, setup.URI
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "me-two-factor-enable",
		Method:      http.MethodPost,
		Path:        twoFactorPath,
		Summary:     "Turn two-factor sign-in on",
		Description: "Confirm a started setup with a code from the authenticator app. Returns the recovery codes and signs out the caller's other sessions; API tokens keep working.",
		Tags:        []string{"me"},
	}, func(ctx context.Context, in *EnableTwoFactorInput) (*RecoveryCodesOutput, error) {
		sess, err := middleware.RequireSession(ctx)
		if err != nil {
			return nil, err
		}
		codes, err := deps.Service.EnableTwoFactor(ctx, sess, in.Body.SetupToken, in.Body.Code)
		if err != nil {
			return nil, twoFactorError(err)
		}
		return recoveryCodesOutput(codes), nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "me-two-factor-recovery-codes",
		Method:      http.MethodPost,
		Path:        twoFactorPath + "/recovery-codes",
		Summary:     "Make new recovery codes",
		Description: "Check the caller's password and replace their recovery codes; the earlier ones stop working.",
		Tags:        []string{"me"},
	}, func(ctx context.Context, in *ConfirmPasswordInput) (*RecoveryCodesOutput, error) {
		sess, err := middleware.RequireSession(ctx)
		if err != nil {
			return nil, err
		}
		codes, err := deps.Service.NewRecoveryCodes(ctx, sess, in.Body.Password)
		if err != nil {
			return nil, twoFactorError(err)
		}
		return recoveryCodesOutput(codes), nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "me-two-factor-disable",
		Method:        http.MethodPost,
		Path:          twoFactorPath + "/disable",
		Summary:       "Turn two-factor sign-in off",
		Description:   "Check the caller's password and drop their authenticator secret and recovery codes.",
		Tags:          []string{"me"},
		DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *ConfirmPasswordInput) (*struct{}, error) {
		sess, err := middleware.RequireSession(ctx)
		if err != nil {
			return nil, err
		}
		return nil, twoFactorError(deps.Service.DisableTwoFactor(ctx, sess, in.Body.Password))
	})
}

// twoFactorError maps the service's errors. Never 401 or 403: the dash reads
// those as a dead session and a missing permission.
func twoFactorError(err error) error {
	switch {
	case errors.Is(err, password.ErrTooManyAttempts):
		return huma.Error429TooManyRequests("Too many password attempts. Try again in a few minutes.")
	case errors.Is(err, authsvc.ErrInvalidCredentials):
		return huma.Error422UnprocessableEntity("Incorrect password.")
	case errors.Is(err, authsvc.ErrInvalidCode):
		return huma.Error422UnprocessableEntity("This code is wrong. Check that your phone's clock is right and try the current one.")
	case errors.Is(err, authsvc.ErrSetupExpired):
		return huma.Error422UnprocessableEntity("This setup has expired. Start again.")
	case errors.Is(err, authsvc.ErrTwoFactorNoPassword):
		return huma.Error422UnprocessableEntity("Your account has no password, so there is no password sign-in to protect.")
	case errors.Is(err, authsvc.ErrTwoFactorOn):
		return huma.Error409Conflict("Two-factor sign-in is already on.")
	case errors.Is(err, authsvc.ErrTwoFactorOff):
		return huma.Error409Conflict("Two-factor sign-in is off.")
	}
	return err
}
