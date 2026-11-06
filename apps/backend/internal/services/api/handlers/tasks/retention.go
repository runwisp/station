package taskshandlers

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/domain"
)

// OrgRetentionInput is GET /api/v1/orgs/{orgId}/settings/retention.
type OrgRetentionInput struct {
	OrgID string `path:"orgId"`
}

// SetOrgRetentionInput is the PUT body. An omitted field resets that knob to
// the station default.
type SetOrgRetentionInput struct {
	OrgID string `path:"orgId"`
	Body  struct {
		Runs      *int `json:"runs,omitempty" minimum:"0" doc:"runs a task without its own retention keeps; 0 keeps them all; omit for the station default"`
		AuditDays *int `json:"auditDays,omitempty" minimum:"0" maximum:"36500" doc:"days audit log events are kept; 0 keeps them; omit for the station default"`
	}
}

// OrgRetentionOutput reports the org's overrides and the station defaults
// they fall back to.
type OrgRetentionOutput struct {
	Body struct {
		Runs             *int    `json:"runs,omitempty" doc:"the org's run retention; absent: the station default applies"`
		RunsDefault      int     `json:"runsDefault" doc:"the station default (RUNWISP_RETENTION_RUNS); 0 keeps everything"`
		AuditDays        *int    `json:"auditDays,omitempty" doc:"the org's audit retention in days; absent: the station default applies"`
		AuditDaysDefault float64 `json:"auditDaysDefault" doc:"the station default in days (RUNWISP_AUDIT_RETENTION); 0 keeps everything"`
	}
}

func registerOrgRetention(api huma.API, deps Deps) {
	const path = "/api/v1/orgs/{orgId}/settings/retention"
	out := func(v domain.OrgRetention) *OrgRetentionOutput {
		o := &OrgRetentionOutput{}
		o.Body.Runs = v.Runs
		o.Body.AuditDays = v.AuditDays
		o.Body.RunsDefault = deps.RetentionRunsDefault
		o.Body.AuditDaysDefault = deps.AuditRetentionDefault.Hours() / 24
		return o
	}
	huma.Register(api, huma.Operation{
		OperationID: "orgs-retention-get",
		Method:      http.MethodGet,
		Path:        path,
		Summary:     "Get the org's retention settings",
		Description: "How many runs a task keeps when it sets no retention of its own, and how long audit events are kept.",
		Tags:        []string{"orgs"},
		Metadata: map[string]any{
			middleware.MetaPermissions:      []string{"org.read"},
			middleware.MetaRequireActiveOrg: true,
		},
	}, func(ctx context.Context, in *OrgRetentionInput) (*OrgRetentionOutput, error) {
		v, err := deps.Service.OrgRetention(ctx, in.OrgID)
		if err != nil {
			return nil, err
		}
		return out(v), nil
	})
	huma.Register(api, huma.Operation{
		OperationID: "orgs-retention-set",
		Method:      http.MethodPut,
		Path:        path,
		Summary:     "Set the org's retention settings",
		Description: "Run retention applies as new runs start; audit retention as new events are written.",
		Tags:        []string{"orgs"},
		Metadata: map[string]any{
			middleware.MetaPermissions:      []string{"org.manage.settings"},
			middleware.MetaRequireActiveOrg: true,
		},
	}, func(ctx context.Context, in *SetOrgRetentionInput) (*OrgRetentionOutput, error) {
		v := domain.OrgRetention{Runs: in.Body.Runs, AuditDays: in.Body.AuditDays}
		if err := deps.Service.SetOrgRetention(ctx, in.OrgID, v); err != nil {
			return nil, mapErr(err)
		}
		return out(v), nil
	})
}
