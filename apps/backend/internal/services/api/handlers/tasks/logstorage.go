package taskshandlers

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/domain"
)

// logStorageDoc describes the modes once for every log storage field.
const logStorageDoc = "where run logs go: archive (uploaded when the run ends), stream (also uploaded in chunks while it runs, so a runner that dies mid-run still leaves its log), runner (stays on the runner, read on demand)"

// OrgLogStorageInput is GET/PUT /api/v1/orgs/{orgId}/settings/log-storage.
type OrgLogStorageInput struct {
	OrgID string `path:"orgId"`
}

// SetOrgLogStorageInput is the PUT body.
type SetOrgLogStorageInput struct {
	OrgID string `path:"orgId"`
	Body  struct {
		Mode string `json:"mode" enum:"inherit,archive,stream,runner" doc:"the org's mode; inherit uses the deployment default"`
	}
}

// OrgLogStorageOutput reports the org's mode and the deployment default it
// falls back to.
type OrgLogStorageOutput struct {
	Body struct {
		Mode    string `json:"mode" enum:"inherit,archive,stream,runner" doc:"the org's mode; inherit uses the deployment default"`
		Default string `json:"default" enum:"archive,stream,runner" doc:"the deployment default"`
	}
}

func registerOrgLogStorage(api huma.API, deps Deps) {
	const path = "/api/v1/orgs/{orgId}/settings/log-storage"
	out := func(mode domain.LogStorage) *OrgLogStorageOutput {
		o := &OrgLogStorageOutput{}
		o.Body.Mode = mode.API()
		o.Body.Default = string(deps.LogStorageDefault)
		return o
	}
	huma.Register(api, huma.Operation{
		OperationID: "orgs-log-storage-get",
		Method:      http.MethodGet,
		Path:        path,
		Summary:     "Get the org's log storage mode",
		Description: "The mode tasks inherit unless they pick their own: " + logStorageDoc + ".",
		Tags:        []string{"orgs"},
		Metadata: map[string]any{
			middleware.MetaPermissions:      []string{"org.read"},
			middleware.MetaRequireActiveOrg: true,
		},
	}, func(ctx context.Context, in *OrgLogStorageInput) (*OrgLogStorageOutput, error) {
		mode, err := deps.Service.OrgLogStorage(ctx, in.OrgID)
		if err != nil {
			return nil, err
		}
		return out(mode), nil
	})
	huma.Register(api, huma.Operation{
		OperationID: "orgs-log-storage-set",
		Method:      http.MethodPut,
		Path:        path,
		Summary:     "Set the org's log storage mode",
		Description: "Applies to runs dispatched from now on: " + logStorageDoc + ".",
		Tags:        []string{"orgs"},
		Metadata: map[string]any{
			middleware.MetaPermissions:      []string{"org.manage.settings"},
			middleware.MetaRequireActiveOrg: true,
		},
	}, func(ctx context.Context, in *SetOrgLogStorageInput) (*OrgLogStorageOutput, error) {
		mode := domain.LogStorageFromAPI(in.Body.Mode)
		if err := deps.Service.SetOrgLogStorage(ctx, in.OrgID, mode); err != nil {
			return nil, err
		}
		return out(mode), nil
	})
}
