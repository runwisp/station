// Package notificationshandlers exposes the notification-config REST surface:
// notifier (channel) CRUD and routing-rule CRUD. The in-app inbox endpoints
// live alongside in inbox.go.
//
// Hard rule 1: this package never imports internal/db. It calls the
// notifymgmt.Service use-case façade.
package notificationshandlers

import (
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/pagecursor"
)

// NotifierDTO is the JSON shape for a configured channel. Secret values are
// never returned: SecretKeys lists which secret fields are set so the UI can
// render a "configured" indicator.
type NotifierDTO struct {
	ID          string            `json:"id"`
	Type        string            `json:"type"`
	Enabled     bool              `json:"enabled"`
	DisplayName string            `json:"displayName"`
	Config      map[string]string `json:"config"`
	SecretKeys  []string          `json:"secretKeys"`
	CreatedAt   time.Time         `json:"createdAt"`
	UpdatedAt   time.Time         `json:"updatedAt"`
	// The latest outbound delivery outcomes; absent when there was none.
	LastOKAt    *time.Time `json:"lastOkAt,omitempty"`
	LastErrorAt *time.Time `json:"lastErrorAt,omitempty"`
	LastError   string     `json:"lastError,omitempty"`
}

func toNotifierDTO(n domain.Notifier) NotifierDTO {
	cfg := n.Config
	if cfg == nil {
		cfg = map[string]string{}
	}
	keys := n.SecretKeys
	if keys == nil {
		keys = []string{}
	}
	return NotifierDTO{
		ID:          n.ID,
		Type:        string(n.Type),
		Enabled:     n.Enabled,
		DisplayName: n.DisplayName,
		Config:      cfg,
		SecretKeys:  keys,
		CreatedAt:   n.CreatedAt,
		UpdatedAt:   n.UpdatedAt,
		LastOKAt:    n.LastOKAt,
		LastErrorAt: n.LastErrorAt,
		LastError:   n.LastError,
	}
}

// RouteDTO is the JSON shape for a routing rule.
type RouteDTO struct {
	ID          string    `json:"id"`
	Enabled     bool      `json:"enabled"`
	Kinds       []string  `json:"kinds"`
	MinSeverity string    `json:"minSeverity"`
	TaskGlob    string    `json:"taskGlob"`
	NotifierIDs []string  `json:"notifierIds"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

func toRouteDTO(r domain.NotificationRoute) RouteDTO {
	kinds := r.Kinds
	if kinds == nil {
		kinds = []string{}
	}
	ids := r.NotifierIDs
	if ids == nil {
		ids = []string{}
	}
	return RouteDTO{
		ID:          r.ID,
		Enabled:     r.Enabled,
		Kinds:       kinds,
		MinSeverity: r.MinSeverity,
		TaskGlob:    r.TaskGlob,
		NotifierIDs: ids,
		CreatedAt:   r.CreatedAt,
		UpdatedAt:   r.UpdatedAt,
	}
}

// ---------- notifier inputs / outputs ----------

type ListNotifiersInput struct {
	OrgID string `path:"orgId"`
	pagecursor.Params
}

type ListNotifiersOutput struct {
	Body struct {
		Notifiers []NotifierDTO `json:"notifiers"`
		pagecursor.Page
	}
}

