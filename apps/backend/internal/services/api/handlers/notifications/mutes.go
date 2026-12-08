package notificationshandlers

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/domain"
)

// NotificationMuteDTO is a task or runner whose notifications are off.
type NotificationMuteDTO struct {
	Kind     string `json:"kind" enum:"task,runner"`
	TargetID string `json:"targetId"`
}

type ListMutesInput struct {
	OrgID string `path:"orgId"`
}

type ListMutesOutput struct {
	Body struct {
		Mutes []NotificationMuteDTO `json:"mutes"`
	}
}

type SetMuteInput struct {
	OrgID    string `path:"orgId"`
	Kind     string `path:"kind" enum:"task,runner"`
	TargetID string `path:"targetId" maxLength:"200"`
}

// registerMuteRoutes mounts turning a task's or runner's notifications off
// (PUT) and back on (DELETE), and the list of those turned off.
func registerMuteRoutes(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "notification-mutes-list",
		Method:      http.MethodGet,
		Path:        "/api/v1/orgs/{orgId}/notification-mutes",
		Summary:     "List the tasks and runners with notifications off",
		Tags:        []string{"notifications"},
		Metadata:    map[string]any{middleware.MetaPermissions: []string{permRead}},
	}, func(ctx context.Context, in *ListMutesInput) (*ListMutesOutput, error) {
		list, err := deps.Service.ListMutes(ctx, in.OrgID)
		if err != nil {
			return nil, mapErr(err)
		}
		out := &ListMutesOutput{}
		out.Body.Mutes = make([]NotificationMuteDTO, len(list))
		for i, m := range list {
			out.Body.Mutes[i] = NotificationMuteDTO{Kind: m.Kind, TargetID: m.TargetID}
		}
		return out, nil
	})

	set := func(muted bool) func(context.Context, *SetMuteInput) (*struct{}, error) {
		return func(ctx context.Context, in *SetMuteInput) (*struct{}, error) {
			m := domain.NotificationMute{Kind: in.Kind, TargetID: in.TargetID}
			if err := deps.Service.SetMute(ctx, in.OrgID, m, muted); err != nil {
				return nil, mapErr(err)
			}
			return nil, nil
		}
	}
	huma.Register(api, huma.Operation{
		OperationID:   "notification-mutes-put",
		Method:        http.MethodPut,
		Path:          "/api/v1/orgs/{orgId}/notification-mutes/{kind}/{targetId}",
		Summary:       "Turn a task's or runner's notifications off",
		Tags:          []string{"notifications"},
		DefaultStatus: http.StatusNoContent,
		Metadata:      map[string]any{middleware.MetaPermissions: []string{permRules}},
	}, set(true))
	huma.Register(api, huma.Operation{
		OperationID:   "notification-mutes-delete",
		Method:        http.MethodDelete,
		Path:          "/api/v1/orgs/{orgId}/notification-mutes/{kind}/{targetId}",
		Summary:       "Turn a task's or runner's notifications back on",
		Tags:          []string{"notifications"},
		DefaultStatus: http.StatusNoContent,
		Metadata:      map[string]any{middleware.MetaPermissions: []string{permRules}},
	}, set(false))
}
