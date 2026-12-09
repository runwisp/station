package notificationshandlers

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/rbac"
)

// NotificationDTO is one in-app inbox row. ReadAt is null while unread.
type NotificationDTO struct {
	ID             string      `json:"id"`
	Fingerprint    string      `json:"fingerprint"`
	Kind           string      `json:"kind"`
	Severity       string      `json:"severity"`
	TaskName       string      `json:"taskName"`
	TaskID         string      `json:"taskId"`
	ExecutionID    string      `json:"runId"`
	RunnerID       string      `json:"runnerId" doc:"the runner the event is about; empty when none"`
	Title          string      `json:"title"`
	Body           string      `json:"body"`
	Count          int         `json:"count"`
	Occurrences    []time.Time `json:"occurrences"`
	CreatedAt      time.Time   `json:"createdAt"`
	LastOccurredAt time.Time   `json:"lastOccurredAt"`
	ReadAt         *time.Time  `json:"readAt,omitempty"`
}

func toNotificationDTO(n domain.Notification) NotificationDTO {
	occ := n.Occurrences
	if occ == nil {
		occ = []time.Time{}
	}
	return NotificationDTO{
		ID:             n.ID,
		Fingerprint:    n.Fingerprint,
		Kind:           n.Kind,
		Severity:       n.Severity,
		TaskName:       n.TaskName,
		TaskID:         n.TaskID,
		ExecutionID:    n.ExecutionID,
		RunnerID:       n.RunnerID,
		Title:          n.Title,
		Body:           n.Body,
		Count:          n.Count,
		Occurrences:    occ,
		CreatedAt:      n.CreatedAt,
		LastOccurredAt: n.LastOccurredAt,
		ReadAt:         n.ReadAt,
	}
}

// RegisterInbox mounts the in-app inbox endpoints: list (cursor-paged),
// unread-count, and the mark read/unread/read-all mutations. The live SSE push
// is served separately as a raw chi route (see sse.InboxHandler).
func RegisterInbox(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "notifications-list",
		Method:      http.MethodGet,
		Path:        "/api/v1/orgs/{orgId}/notifications",
		Summary:     "List in-app notifications",
		Tags:        []string{"notifications"},
		Metadata:    map[string]any{middleware.MetaPermissions: []string{permRead}},
	}, func(ctx context.Context, in *ListInboxInput) (*ListInboxOutput, error) {
		filter := domain.NotificationFilter{TaskIDs: in.TaskIDs, RunnerID: in.RunnerID}
		page, err := deps.Service.ListInbox(ctx, in.OrgID, callerID(ctx), callerScope(ctx), filter, in.Limit, in.After)
		if err != nil {
			return nil, mapErr(err)
		}
		out := &ListInboxOutput{}
		out.Body.Notifications = make([]NotificationDTO, len(page.Notifications))
		for i, n := range page.Notifications {
			out.Body.Notifications[i] = toNotificationDTO(n)
		}
		out.Body.UnreadCount = page.UnreadCount
		out.Body.NextCursor = page.NextCursor
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "notifications-unread-count",
		Method:      http.MethodGet,
		Path:        "/api/v1/orgs/{orgId}/notifications/unread-count",
		Summary:     "Count unread in-app notifications",
		Tags:        []string{"notifications"},
		Metadata:    map[string]any{middleware.MetaPermissions: []string{permRead}},
	}, func(ctx context.Context, in *UnreadCountInput) (*UnreadCountOutput, error) {
		n, err := deps.Service.UnreadCount(ctx, in.OrgID, callerID(ctx), callerScope(ctx))
		if err != nil {
			return nil, mapErr(err)
		}
		out := &UnreadCountOutput{}
		out.Body.UnreadCount = n
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "notifications-mark-read",
		Method:        http.MethodPost,
		Path:          "/api/v1/orgs/{orgId}/notifications/{notificationId}/read",
		Summary:       "Mark a notification read",
		Tags:          []string{"notifications"},
		DefaultStatus: http.StatusNoContent,
		Metadata:      map[string]any{middleware.MetaPermissions: []string{permRead}},
	}, func(ctx context.Context, in *NotificationPathInput) (*DeleteOutput, error) {
		if err := deps.Service.MarkRead(ctx, in.OrgID, callerID(ctx), callerScope(ctx), in.NotificationID); err != nil {
			return nil, mapErr(err)
		}
		return &DeleteOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "notifications-mark-unread",
		Method:        http.MethodPost,
		Path:          "/api/v1/orgs/{orgId}/notifications/{notificationId}/unread",
		Summary:       "Mark a notification unread",
		Tags:          []string{"notifications"},
		DefaultStatus: http.StatusNoContent,
		Metadata:      map[string]any{middleware.MetaPermissions: []string{permRead}},
	}, func(ctx context.Context, in *NotificationPathInput) (*DeleteOutput, error) {
		if err := deps.Service.MarkUnread(ctx, in.OrgID, callerID(ctx), callerScope(ctx), in.NotificationID); err != nil {
			return nil, mapErr(err)
		}
		return &DeleteOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "notifications-mark-all-read",
		Method:        http.MethodPost,
		Path:          "/api/v1/orgs/{orgId}/notifications/read-all",
		Summary:       "Mark all notifications read",
		Tags:          []string{"notifications"},
		DefaultStatus: http.StatusNoContent,
		Metadata:      map[string]any{middleware.MetaPermissions: []string{permRead}},
	}, func(ctx context.Context, in *MarkAllReadInput) (*DeleteOutput, error) {
		if err := deps.Service.MarkAllRead(ctx, in.OrgID, callerID(ctx), callerScope(ctx)); err != nil {
			return nil, mapErr(err)
		}
		return &DeleteOutput{}, nil
	})
}

// callerID is the signed-in user (an API token's creator), whose read state
// the inbox reads and writes. The Permissions middleware already required a
// session.
func callerID(ctx context.Context) string {
	sess, _ := middleware.SessionFromContext(ctx)
	return sess.UserID
}

// callerScope is what of the inbox the caller may read: the rows of the tasks
// and runners its (org-scoped) session can read, plus those about neither.
func callerScope(ctx context.Context) *domain.NotificationScope {
	sess, _ := middleware.SessionFromContext(ctx)
	return rbac.NotificationScope(sess.Permissions)
}

// ---------- inbox inputs / outputs ----------

type ListInboxInput struct {
	OrgID    string   `path:"orgId"`
	Limit    int      `query:"limit" doc:"Page size (1-200, default 50)"`
	After    string   `query:"after" doc:"nextCursor of the previous page; omit for the newest page"`
	TaskIDs  []string `query:"taskId,explode" maxItems:"200" doc:"Only these tasks' notifications; repeat it for one task's copies on several runners"`
	RunnerID string   `query:"runnerId" doc:"Only this runner's notifications, its tasks' included"`
}

type ListInboxOutput struct {
	Body struct {
		Notifications []NotificationDTO `json:"notifications"`
		UnreadCount   int64             `json:"unreadCount"`
		NextCursor    string            `json:"nextCursor"`
	}
}

type UnreadCountInput struct {
	OrgID string `path:"orgId"`
}

type UnreadCountOutput struct {
	Body struct {
		UnreadCount int64 `json:"unreadCount"`
	}
}

type NotificationPathInput struct {
	OrgID          string `path:"orgId"`
	NotificationID string `path:"notificationId"`
}

type MarkAllReadInput struct {
	OrgID string `path:"orgId"`
}
