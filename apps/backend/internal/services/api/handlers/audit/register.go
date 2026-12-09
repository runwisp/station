// Package audithandlers exposes the org audit log read.
package audithandlers

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/services/api/auditlog"
)

// Deps is what the audit log endpoint needs.
type Deps struct {
	Service *auditlog.Service
	// Users names the actors; nil leaves the names empty.
	Users core.UserNamer
}

// ListInput binds GET /api/v1/orgs/{orgId}/audit-events.
type ListInput struct {
	OrgID      string   `path:"orgId"`
	After      string   `query:"after" doc:"nextCursor of the previous page; empty for the newest events"`
	Limit      int      `query:"limit" minimum:"1" maximum:"200" default:"50"`
	Actor      string   `query:"actor" doc:"only events by this user id"`
	Action     string   `query:"action" doc:"only actions starting with this prefix, e.g. 'task.' or 'member.update'"`
	TargetKind string   `query:"targetKind" doc:"only events on this kind of target (task, runner, member, ...)"`
	TargetIDs  []string `query:"targetId,explode" maxItems:"200" doc:"only events on these target ids; repeat it for one task's copies on several runners"`
}

// AuditEventDTO is one audit log entry.
type AuditEventDTO struct {
	ID          string         `json:"id"`
	At          time.Time      `json:"at"`
	ActorKind   string         `json:"actorKind" enum:"user,api_token,system"`
	ActorUserID string         `json:"actorUserId,omitempty" doc:"the user behind the session or API token"`
	ActorName   string         `json:"actorName,omitempty" doc:"that user's name; empty when the user no longer exists"`
	ActorIP     string         `json:"actorIp,omitempty" doc:"the client IP the change came from; absent for system events and older events"`
	Action      string         `json:"action" doc:"<target kind>.<verb>, e.g. task.update"`
	TargetKind  string         `json:"targetKind,omitempty"`
	TargetID    string         `json:"targetId,omitempty"`
	TargetName  string         `json:"targetName,omitempty"`
	Details     map[string]any `json:"details,omitempty"`
}

// ListOutput is one page of audit events, newest first.
type ListOutput struct {
	Body struct {
		Events     []AuditEventDTO `json:"events"`
		NextCursor string          `json:"nextCursor,omitempty" doc:"pass as after for the next page; absent on the last page"`
	}
}

// Register mounts the audit log endpoint on api.
func Register(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "audit-events-list",
		Method:      http.MethodGet,
		Path:        "/api/v1/orgs/{orgId}/audit-events",
		Summary:     "List the audit log",
		Description: "Who changed what in the organization, newest first: tasks and their schedules, runners, members, roles, API tokens, notifiers, notification routes, settings, manual runs and stops. Events are kept for the configured retention (RUNWISP_AUDIT_RETENTION). Needs a license: without one nothing is recorded and this returns 403.",
		Tags:        []string{"audit"},
		Metadata: map[string]any{
			middleware.MetaPermissions: []string{"org.manage.audit"},
		},
	}, func(ctx context.Context, in *ListInput) (*ListOutput, error) {
		events, next, err := deps.Service.List(ctx, in.OrgID, domain.AuditEventFilter{
			Before:       in.After,
			ActorUserID:  in.Actor,
			ActionPrefix: in.Action,
			TargetKind:   in.TargetKind,
			TargetIDs:    in.TargetIDs,
			Limit:        in.Limit,
		})
		if err != nil {
			return nil, listError(err)
		}
		names := actorNames(ctx, deps.Users, events)
		out := &ListOutput{}
		out.Body.NextCursor = next
		out.Body.Events = make([]AuditEventDTO, len(events))
		for i, e := range events {
			out.Body.Events[i] = AuditEventDTO{
				ID:          e.ID,
				At:          e.At,
				ActorKind:   string(e.ActorKind),
				ActorUserID: e.ActorUserID,
				ActorName:   names[e.ActorUserID],
				ActorIP:     e.ActorIP,
				Action:      e.Action,
				TargetKind:  e.TargetKind,
				TargetID:    e.TargetID,
				TargetName:  e.TargetName,
				Details:     e.Details,
			}
		}
		return out, nil
	})
	registerExport(api, deps)
}

// listError maps a List failure to its response.
func listError(err error) error {
	if errors.Is(err, auditlog.ErrUnlicensed) {
		return huma.Error403Forbidden("The audit log needs a license. The installation's operator can add one on the Station page.")
	}
	return huma.Error500InternalServerError("Couldn't load the audit log.", err)
}

// actorNames names the page's actors. A failed lookup only costs the names.
func actorNames(ctx context.Context, users core.UserNamer, events []domain.AuditEvent) map[string]string {
	if users == nil {
		return nil
	}
	ids := make([]string, 0, len(events))
	for _, e := range events {
		ids = append(ids, e.ActorUserID)
	}
	names, err := users.UserNames(ctx, ids)
	if err != nil {
		return nil
	}
	return names
}
