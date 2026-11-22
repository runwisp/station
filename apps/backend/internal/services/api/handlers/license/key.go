package licensehandlers

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/core"
)

// SetKeyInput is a license key to set; "" removes it.
type SetKeyInput struct {
	Body struct {
		Key string `json:"key" maxLength:"4096" doc:"a license key (rwlic_…); empty removes it"`
	}
}

// KeyOutput is the license after the change.
type KeyOutput struct {
	Body InstanceLicenseDTO
}

// MoveInput has no parameters.
type MoveInput struct{}

func registerKey(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "license-key-set",
		Method:      http.MethodPut,
		Path:        "/api/v1/license/key",
		Summary:     "Set the license key",
		Description: "Sets the license key, or removes it. An online key is checked with the license server first and is kept only if the server leases it to this station, or reports it in use on another station (see the move endpoint). Only for the installation operator, and not while RUNWISP_LICENSE_KEY is set.",
		Tags:        []string{"license"},
	}, func(ctx context.Context, in *SetKeyInput) (*KeyOutput, error) {
		return changeKey(ctx, deps, func(l core.License) error { return l.SetKey(ctx, in.Body.Key) })
	})
	huma.Register(api, huma.Operation{
		OperationID: "license-move",
		Method:      http.MethodPost,
		Path:        "/api/v1/license/move",
		Summary:     "Move the license key here",
		Description: "Takes over an online key that is active on another station; that station falls back to Community on its next renewal. Only for the installation operator.",
		Tags:        []string{"license"},
	}, func(ctx context.Context, _ *MoveInput) (*KeyOutput, error) {
		return changeKey(ctx, deps, func(l core.License) error { return l.Move(ctx) })
	})
}

func changeKey(ctx context.Context, deps Deps, change func(core.License) error) (*KeyOutput, error) {
	if !isOperator(ctx, deps.Operator) {
		return nil, huma.Error403Forbidden("Only the installation operator can change the license.")
	}
	if deps.License == nil {
		return nil, huma.Error503ServiceUnavailable("The license isn't available.")
	}
	if err := change(deps.License); err != nil {
		var kerr *core.LicenseKeyError
		if errors.As(err, &kerr) {
			return nil, huma.Error422UnprocessableEntity(kerr.Reason)
		}
		return nil, huma.Error500InternalServerError("Couldn't save the license key.", err)
	}
	return &KeyOutput{Body: licenseDTO(deps.License.Status(), deps.LiveMachines)}, nil
}
