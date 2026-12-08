package notificationshandlers

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/platform/httpx"
	"github.com/runwisp/station-backend/internal/platform/pagecursor"
	"github.com/runwisp/station-backend/internal/services/api/notifymgmt"
)

// Deps bundles the collaborators the notification handlers need.
type Deps struct {
	Service *notifymgmt.Service
}

// Register mounts the notifier + route CRUD endpoints and the in-app inbox
// endpoints (inbox.go) on api. The live inbox SSE push is a raw chi route
// served by sse.InboxHandler, mounted by the router.
func Register(api huma.API, deps Deps) {
	registerNotifierRoutes(api, deps)
	registerRouteRoutes(api, deps)
	RegisterInbox(api, deps)
	registerMuteRoutes(api, deps)
}

const (
	permRead     = "notifications.read"
	permChannels = "notifications.manage.channels"
	permRules    = "notifications.manage.rules"
)

// idListSort names the order the channel and rule lists page in.
const idListSort = "id"

func registerNotifierRoutes(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "notifiers-list",
		Method:      http.MethodGet,
		Path:        "/api/v1/orgs/{orgId}/notifiers",
		Summary:     "List notification channels",
		Tags:        []string{"notifications"},
		Metadata:    map[string]any{middleware.MetaPermissions: []string{permRead}},
	}, func(ctx context.Context, in *ListNotifiersInput) (*ListNotifiersOutput, error) {
		var after string
		if in.After != "" {
			if err := pagecursor.Decode(in.After, idListSort, &after); err != nil {
				return nil, huma.Error400BadRequest("invalid cursor")
			}
		}
		list, more, total, err := deps.Service.ListNotifiers(ctx, in.OrgID, after, in.Limit)
		if err != nil {
			return nil, mapErr(err)
		}
		out := &ListNotifiersOutput{}
		out.Body.Notifiers = make([]NotifierDTO, len(list))
		for i, n := range list {
			out.Body.Notifiers[i] = toNotifierDTO(n)
		}
		if more {
			out.Body.NextCursor = pagecursor.Encode(idListSort, list[len(list)-1].ID)
		}
		if total != nil {
			out.Body.SetTotal(*total)
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "notifiers-create",
		Method:        http.MethodPost,
		Path:          "/api/v1/orgs/{orgId}/notifiers",
		Summary:       "Create a notification channel",
		Tags:          []string{"notifications"},
		DefaultStatus: http.StatusCreated,
		Metadata:      map[string]any{middleware.MetaPermissions: []string{permChannels}},
	}, func(ctx context.Context, in *CreateNotifierInput) (*NotifierOutput, error) {
		n, err := deps.Service.CreateNotifier(ctx, notifymgmt.CreateNotifierInput{
			OrgID:       in.OrgID,
			Type:        in.Body.Type,
			Enabled:     in.Body.Enabled,
			DisplayName: in.Body.DisplayName,
			Fields:      mergeFields(in.Body.Config, in.Body.Secrets),
		})
		if err != nil {
			return nil, mapErr(err)
		}
		out := &NotifierOutput{}
		out.Body.Notifier = toNotifierDTO(n)
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "notifiers-get",
		Method:      http.MethodGet,
		Path:        "/api/v1/orgs/{orgId}/notifiers/{notifierId}",
		Summary:     "Get a notification channel",
		Tags:        []string{"notifications"},
		Metadata:    map[string]any{middleware.MetaPermissions: []string{permRead}},
	}, func(ctx context.Context, in *NotifierPathInput) (*NotifierOutput, error) {
		n, err := deps.Service.GetNotifier(ctx, in.OrgID, in.NotifierID)
		if err != nil {
			return nil, mapErr(err)
		}
		out := &NotifierOutput{}
		out.Body.Notifier = toNotifierDTO(n)
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "notifiers-update",
		Method:      http.MethodPatch,
		Path:        "/api/v1/orgs/{orgId}/notifiers/{notifierId}",
		Summary:     "Update a notification channel",
		Tags:        []string{"notifications"},
		Metadata:    map[string]any{middleware.MetaPermissions: []string{permChannels}},
	}, func(ctx context.Context, in *UpdateNotifierInput) (*NotifierOutput, error) {
		n, err := deps.Service.UpdateNotifier(ctx, notifymgmt.UpdateNotifierInput{
			OrgID:       in.OrgID,
			ID:          in.NotifierID,
			Enabled:     in.Body.Enabled,
			DisplayName: in.Body.DisplayName,
			Fields:      mergeFields(in.Body.Config, in.Body.Secrets),
		})
		if err != nil {
			return nil, mapErr(err)
		}
		out := &NotifierOutput{}
		out.Body.Notifier = toNotifierDTO(n)
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "notifiers-delete",
		Method:        http.MethodDelete,
		Path:          "/api/v1/orgs/{orgId}/notifiers/{notifierId}",
		Summary:       "Delete a notification channel",
		Tags:          []string{"notifications"},
		DefaultStatus: http.StatusNoContent,
		Metadata:      map[string]any{middleware.MetaPermissions: []string{permChannels}},
	}, func(ctx context.Context, in *NotifierPathInput) (*DeleteOutput, error) {
		if err := deps.Service.DeleteNotifier(ctx, in.OrgID, in.NotifierID); err != nil {
			return nil, mapErr(err)
		}
		return &DeleteOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "notifiers-test",
		Method:        http.MethodPost,
		Path:          "/api/v1/orgs/{orgId}/notifiers/{notifierId}/test",
		Summary:       "Send a test notification",
		Description:   "Deliver a test message through the channel right away, bypassing routing rules. Fails with the channel's error.",
		Tags:          []string{"notifications"},
		DefaultStatus: http.StatusNoContent,
		Metadata:      map[string]any{middleware.MetaPermissions: []string{permChannels}},
	}, func(ctx context.Context, in *NotifierPathInput) (*DeleteOutput, error) {
		if err := deps.Service.TestNotifier(ctx, in.OrgID, in.NotifierID); err != nil {
			return nil, mapErr(err)
		}
		return &DeleteOutput{}, nil
	})
}

func registerRouteRoutes(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "notification-routes-list",
		Method:      http.MethodGet,
		Path:        "/api/v1/orgs/{orgId}/notification-routes",
		Summary:     "List notification routing rules",
		Tags:        []string{"notifications"},
		Metadata:    map[string]any{middleware.MetaPermissions: []string{permRead}},
	}, func(ctx context.Context, in *ListRoutesInput) (*ListRoutesOutput, error) {
		var after string
		if in.After != "" {
			if err := pagecursor.Decode(in.After, idListSort, &after); err != nil {
				return nil, huma.Error400BadRequest("invalid cursor")
			}
		}
		list, more, total, err := deps.Service.ListRoutes(ctx, in.OrgID, after, in.Limit)
		if err != nil {
			return nil, mapErr(err)
		}
		out := &ListRoutesOutput{}
		out.Body.Routes = make([]RouteDTO, len(list))
		for i, r := range list {
			out.Body.Routes[i] = toRouteDTO(r)
		}
		if more {
			out.Body.NextCursor = pagecursor.Encode(idListSort, list[len(list)-1].ID)
		}
		if total != nil {
			out.Body.SetTotal(*total)
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "notification-routes-create",
		Method:        http.MethodPost,
		Path:          "/api/v1/orgs/{orgId}/notification-routes",
		Summary:       "Create a notification routing rule",
		Tags:          []string{"notifications"},
		DefaultStatus: http.StatusCreated,
		Metadata:      map[string]any{middleware.MetaPermissions: []string{permRules}},
	}, func(ctx context.Context, in *CreateRouteInput) (*RouteOutput, error) {
		r, err := deps.Service.CreateRoute(ctx, notifymgmt.RouteInput{
			OrgID:       in.OrgID,
			Enabled:     in.Body.Enabled,
			Kinds:       in.Body.Kinds,
			MinSeverity: in.Body.MinSeverity,
			TaskGlob:    in.Body.TaskGlob,
			RunnerIDs:   in.Body.RunnerIDs,
			NotifierIDs: in.Body.NotifierIDs,
		})
		if err != nil {
			return nil, mapErr(err)
		}
		out := &RouteOutput{}
		out.Body.Route = toRouteDTO(r)
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "notification-routes-update",
		Method:      http.MethodPatch,
		Path:        "/api/v1/orgs/{orgId}/notification-routes/{routeId}",
		Summary:     "Update a notification routing rule",
		Tags:        []string{"notifications"},
		Metadata:    map[string]any{middleware.MetaPermissions: []string{permRules}},
	}, func(ctx context.Context, in *UpdateRouteInput) (*RouteOutput, error) {
		r, err := deps.Service.UpdateRoute(ctx, notifymgmt.RouteInput{
			OrgID:       in.OrgID,
			ID:          in.RouteID,
			Enabled:     in.Body.Enabled,
			Kinds:       in.Body.Kinds,
			MinSeverity: in.Body.MinSeverity,
			TaskGlob:    in.Body.TaskGlob,
			RunnerIDs:   in.Body.RunnerIDs,
			NotifierIDs: in.Body.NotifierIDs,
		})
		if err != nil {
			return nil, mapErr(err)
		}
		out := &RouteOutput{}
		out.Body.Route = toRouteDTO(r)
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "notification-routes-delete",
		Method:        http.MethodDelete,
		Path:          "/api/v1/orgs/{orgId}/notification-routes/{routeId}",
		Summary:       "Delete a notification routing rule",
		Tags:          []string{"notifications"},
		DefaultStatus: http.StatusNoContent,
		Metadata:      map[string]any{middleware.MetaPermissions: []string{permRules}},
	}, func(ctx context.Context, in *RoutePathInput) (*DeleteOutput, error) {
		if err := deps.Service.DeleteRoute(ctx, in.OrgID, in.RouteID); err != nil {
			return nil, mapErr(err)
		}
		return &DeleteOutput{}, nil
	})
}

// mapErr translates notifymgmt sentinels into HTTP status codes and
// sentences, appending the field or value the error names.
func mapErr(err error) error {
	d := func(sentinel error) string { return httpx.ErrDetail(err, sentinel) }
	switch {
	case errors.Is(err, notifymgmt.ErrNotifierNotFound):
		return huma.Error404NotFound("Channel not found.")
	case errors.Is(err, notifymgmt.ErrRouteNotFound):
		return huma.Error404NotFound("Routing rule not found.")
	case errors.Is(err, notifymgmt.ErrNotificationNotFound):
		return huma.Error404NotFound("Notification not found.")
	case errors.Is(err, notifymgmt.ErrInvalidType):
		return huma.Error422UnprocessableEntity("Unknown channel type: " + d(notifymgmt.ErrInvalidType))
	case errors.Is(err, notifymgmt.ErrMissingField):
		return huma.Error422UnprocessableEntity("Fill in the required field: " + d(notifymgmt.ErrMissingField))
	case errors.Is(err, notifymgmt.ErrInvalidField):
		// The detail is a whole sentence ("Webhook URL must be ...").
		return huma.Error422UnprocessableEntity(d(notifymgmt.ErrInvalidField))
	case errors.Is(err, notifymgmt.ErrInvalidMuteTarget):
		return huma.Error422UnprocessableEntity("Notifications can be turned off for a task or a runner.")
	case errors.Is(err, notifymgmt.ErrInvalidKind):
		return huma.Error422UnprocessableEntity("Unknown notification event: " + d(notifymgmt.ErrInvalidKind))
	case errors.Is(err, notifymgmt.ErrInvalidSeverity):
		return huma.Error422UnprocessableEntity("Unknown severity: " + d(notifymgmt.ErrInvalidSeverity))
	case errors.Is(err, notifymgmt.ErrUnknownNotifier):
		return huma.Error422UnprocessableEntity("This rule sends to a channel that doesn't exist any more. Pick another channel.")
	case errors.Is(err, notifymgmt.ErrTestUnsupported):
		return huma.Error422UnprocessableEntity("In-app channels deliver to the inbox, so there is nothing to test.")
	case errors.Is(err, notifymgmt.ErrTestLimited):
		return huma.Error429TooManyRequests("Too many test notifications. Try again in a few minutes.")
	case errors.Is(err, notifymgmt.ErrTestFailed):
		return huma.Error422UnprocessableEntity("The test notification couldn't be delivered: " + d(notifymgmt.ErrTestFailed))
	case errors.Is(err, notifymgmt.ErrNotifierLimit):
		return huma.Error403Forbidden("This organization already has as many channels as it may. Delete one first.")
	case errors.Is(err, notifymgmt.ErrRouteLimit):
		return huma.Error403Forbidden("This organization already has as many routing rules as it may. Delete one first.")
	case errors.Is(err, notifymgmt.ErrSecretsDisabled):
		return huma.Error400BadRequest("Channels with credentials need secret storage. Set RUNWISP_NOTIFY_SECRET_KEY on the station.")
	default:
		return err
	}
}
