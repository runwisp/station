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
	RunnerIDs   []string  `json:"runnerIds"`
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
	runners := r.RunnerIDs
	if runners == nil {
		runners = []string{}
	}
	return RouteDTO{
		ID:          r.ID,
		Enabled:     r.Enabled,
		Kinds:       kinds,
		MinSeverity: r.MinSeverity,
		TaskGlob:    r.TaskGlob,
		RunnerIDs:   runners,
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

type notifierBody struct {
	Type        string            `json:"type" enum:"inapp,webhook,slack,telegram,discord,ntfy,gotify,pushover,smtp,sendmail" doc:"Channel type"`
	Enabled     bool              `json:"enabled" doc:"Whether the channel is active"`
	DisplayName string            `json:"displayName,omitempty" doc:"Operator-facing label"`
	Config      map[string]string `json:"config,omitempty" doc:"Non-secret fields (channel, host, chat_id, ...)"`
	Secrets     map[string]string `json:"secrets,omitempty" doc:"Secret fields (webhook url, bot_token, password). Write-only; never returned. Omitted/empty on update preserves the stored value."`
}

type CreateNotifierInput struct {
	OrgID string `path:"orgId"`
	Body  notifierBody
}

type NotifierOutput struct {
	Body struct {
		Notifier NotifierDTO `json:"notifier"`
	}
}

type NotifierPathInput struct {
	OrgID      string `path:"orgId"`
	NotifierID string `path:"notifierId"`
}

type UpdateNotifierInput struct {
	OrgID      string `path:"orgId"`
	NotifierID string `path:"notifierId"`
	Body       notifierBody
}

type DeleteOutput struct{}

// ---------- route inputs / outputs ----------

type ListRoutesInput struct {
	OrgID string `path:"orgId"`
	pagecursor.Params
}

type ListRoutesOutput struct {
	Body struct {
		Routes []RouteDTO `json:"routes"`
		pagecursor.Page
	}
}

type routeBody struct {
	Enabled     bool     `json:"enabled" doc:"Whether the rule is active"`
	Kinds       []string `json:"kinds,omitempty" doc:"Event kinds to match; empty = all"`
	MinSeverity string   `json:"minSeverity,omitempty" enum:",info,warn,error" doc:"Minimum severity; empty = all"`
	TaskGlob    string   `json:"taskGlob,omitempty" doc:"Task-name globs to match, comma-separated; empty = all"`
	RunnerIDs   []string `json:"runnerIds,omitempty" maxItems:"200" doc:"Runners whose events to match; empty = all runners"`
	NotifierIDs []string `json:"notifierIds" doc:"Notifier ids to fire when the predicate matches"`
}

type CreateRouteInput struct {
	OrgID string `path:"orgId"`
	Body  routeBody
}

type RouteOutput struct {
	Body struct {
		Route RouteDTO `json:"route"`
	}
}

type RoutePathInput struct {
	OrgID   string `path:"orgId"`
	RouteID string `path:"routeId"`
}

type UpdateRouteInput struct {
	OrgID   string `path:"orgId"`
	RouteID string `path:"routeId"`
	Body    routeBody
}

// mergeFields combines the separate config + secrets maps the API accepts into
// the single field map the service partitions. Secrets win on key collision.
func mergeFields(config, secrets map[string]string) map[string]string {
	out := make(map[string]string, len(config)+len(secrets))
	for k, v := range config {
		out[k] = v
	}
	for k, v := range secrets {
		out[k] = v
	}
	return out
}
