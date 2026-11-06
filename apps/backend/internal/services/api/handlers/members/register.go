package membershandlers

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/httpx"
	"github.com/runwisp/station-backend/internal/platform/pagecursor"
	"github.com/runwisp/station-backend/internal/rbac"
	"github.com/runwisp/station-backend/internal/services/api/orgmgmt"
)

// Deps is the bundle of collaborators every handler in this package needs.
type Deps struct {
	Service *orgmgmt.Service
	// EmailEnabled reports whether invites can be emailed (SMTP configured).
	EmailEnabled bool
}

// Register mounts every /api/v1/orgs/{orgId}/members operation on api.
func Register(api huma.API, deps Deps) {
	registerList(api, deps)
	registerMe(api, deps)
	registerInvite(api, deps)
	registerGet(api, deps)
	registerUpdate(api, deps)
	registerDelete(api, deps)
	registerInviteLink(api, deps)
}

func registerList(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "members-list",
		Method:      http.MethodGet,
		Path:        "/api/v1/orgs/{orgId}/members",
		Summary:     "List members",
		Tags:        []string{"members"},
		Metadata: map[string]any{
			middleware.MetaPermissions:      []string{"members.read"},
			middleware.MetaRequireActiveOrg: true,
		},
	}, func(ctx context.Context, in *ListMembersInput) (*ListMembersOutput, error) {
		f := domain.MemberListFilter{Q: in.Q, Role: in.Role, Limit: in.Limit}
		if in.After != "" {
			if err := pagecursor.Decode(in.After, memberListSort, &f.After); err != nil {
				return nil, huma.Error400BadRequest("invalid cursor")
			}
		}
		members, more, total, err := deps.Service.ListMembers(ctx, in.OrgID, f)
		if err != nil {
			return nil, err
		}
		out := &ListMembersOutput{}
		out.Body.Members = make([]MemberDTO, len(members))
		for i, m := range members {
			out.Body.Members[i] = toMemberDTO(m)
		}
		if more {
			out.Body.NextCursor = pagecursor.Encode(memberListSort, members[len(members)-1].Member.ID)
		}
		if total != nil {
			out.Body.SetTotal(*total)
		}
		return out, nil
	})
}

// memberListSort names the member list's one order in its cursors.
const memberListSort = "id"

func registerMe(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "members-me",
		Method:      http.MethodGet,
		Path:        "/api/v1/orgs/{orgId}/members/me",
		Summary:     "Get your own membership",
		Description: "The caller's membership in the org, with lastOwner. Any member may read their own.",
		Tags:        []string{"members"},
		Metadata: map[string]any{
			middleware.MetaRequireActiveOrg: true,
		},
	}, func(ctx context.Context, in *MyMemberInput) (*GetMemberOutput, error) {
		sess, err := middleware.RequireSession(ctx)
		if err != nil {
			return nil, err
		}
		m, err := deps.Service.MyMember(ctx, in.OrgID, sess.UserID)
		if err != nil {
			return nil, mapMemberError(err)
		}
		out := &GetMemberOutput{}
		out.Body.Member = toMemberDTO(m)
		out.Body.EmailEnabled = deps.EmailEnabled
		return out, nil
	})
}

func registerInvite(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "members-invite",
		Method:      http.MethodPost,
		Path:        "/api/v1/orgs/{orgId}/members/invite",
		Summary:     "Invite member",
		Description: "Creates a pending membership row and emails a magic-link invite. When email is not configured the response carries inviteUrl instead, for the inviter to send.",
		Tags:        []string{"members"},
		Metadata: map[string]any{
			middleware.MetaPermissions:      []string{"members.manage.invite"},
			middleware.MetaRequireActiveOrg: true,
		},
	}, func(ctx context.Context, in *InviteMemberInput) (*InviteMemberOutput, error) {
		sess, err := middleware.RequireSession(ctx)
		if err != nil {
			return nil, err
		}
		loc, err := time.LoadLocation(in.Body.TimeZone)
		if err != nil {
			loc = time.UTC // a zone this host doesn't know only costs the email its local time
		}
		link, err := deps.Service.InviteMember(ctx, sess, in.OrgID, in.Body.Email, in.Body.Name, loc, in.Body.Roles, in.Body.Permissions)
		if err != nil {
			return nil, mapMemberError(err)
		}
		out := &InviteMemberOutput{}
		out.Body.InviteURL = link
		return out, nil
	})
}

func registerGet(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "members-get",
		Method:      http.MethodGet,
		Path:        "/api/v1/orgs/{orgId}/members/{memberId}",
		Summary:     "Get member",
		Tags:        []string{"members"},
		Metadata: map[string]any{
			middleware.MetaPermissions:      []string{"members.read"},
			middleware.MetaRequireActiveOrg: true,
		},
	}, func(ctx context.Context, in *MemberPathInput) (*GetMemberOutput, error) {
		m, err := deps.Service.GetMember(ctx, in.OrgID, in.MemberID)
		if err != nil {
			return nil, mapMemberError(err)
		}
		out := &GetMemberOutput{}
		out.Body.Member = toMemberDTO(m)
		out.Body.EmailEnabled = deps.EmailEnabled
		return out, nil
	})
}

func registerUpdate(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "members-update",
		Method:      http.MethodPatch,
		Path:        "/api/v1/orgs/{orgId}/members/{memberId}",
		Summary:     "Update member roles + permissions",
		Tags:        []string{"members"},
		Metadata: map[string]any{
			middleware.MetaPermissions:      []string{"members.manage.edit"},
			middleware.MetaRequireActiveOrg: true,
		},
	}, func(ctx context.Context, in *UpdateMemberInput) (*UpdateMemberOutput, error) {
		sess, err := middleware.RequireSession(ctx)
		if err != nil {
			return nil, err
		}
		m, err := deps.Service.UpdateMember(ctx, sess, in.OrgID, in.MemberID, in.Body.Roles, in.Body.Permissions)
		if err != nil {
			return nil, mapMemberError(err)
		}
		out := &UpdateMemberOutput{}
		out.Body.Member = toMemberDTO(m)
		return out, nil
	})
}

func registerDelete(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID:   "members-delete",
		Method:        http.MethodDelete,
		Path:          "/api/v1/orgs/{orgId}/members/{memberId}",
		Summary:       "Remove member",
		Tags:          []string{"members"},
		DefaultStatus: http.StatusNoContent,
		Metadata: map[string]any{
			middleware.MetaPermissions:      []string{"members.manage.remove"},
			middleware.MetaRequireActiveOrg: true,
		},
	}, func(ctx context.Context, in *DeleteMemberInput) (*DeleteMemberOutput, error) {
		sess, err := middleware.RequireSession(ctx)
		if err != nil {
			return nil, err
		}
		if err := deps.Service.RemoveMember(ctx, sess, in.OrgID, in.MemberID); err != nil {
			return nil, mapMemberError(err)
		}
		return &DeleteMemberOutput{}, nil
	})
}

func registerInviteLink(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "members-invite-link",
		Method:      http.MethodPost,
		Path:        "/api/v1/orgs/{orgId}/members/{memberId}/invite-link",
		Summary:     "New invite link",
		Description: "Replaces a pending invite's token and returns the new accept link, for the inviter to send. Links handed out earlier stop working.",
		Tags:        []string{"members"},
		Metadata: map[string]any{
			middleware.MetaPermissions:      []string{"members.manage.invite"},
			middleware.MetaRequireActiveOrg: true,
		},
	}, func(ctx context.Context, in *MemberPathInput) (*InviteLinkOutput, error) {
		sess, err := middleware.RequireSession(ctx)
		if err != nil {
			return nil, err
		}
		link, err := deps.Service.InviteLink(ctx, sess, in.OrgID, in.MemberID)
		if err != nil {
			return nil, mapMemberError(err)
		}
		out := &InviteLinkOutput{}
		out.Body.InviteURL = link
		return out, nil
	})
}

func mapMemberError(err error) error {
	switch {
	case errors.Is(err, orgmgmt.ErrMemberNotFound):
		return huma.Error404NotFound("Member not found.")
	case errors.Is(err, orgmgmt.ErrOrgNotFound):
		return huma.Error404NotFound("Organization not found.")
	case errors.Is(err, orgmgmt.ErrAlreadyMember):
		return huma.Error409Conflict("This person is already a member.")
	case errors.Is(err, orgmgmt.ErrMemberLimit):
		return huma.Error403Forbidden("This organization already has as many members and invites as it may. Remove one first.")
	case errors.Is(err, orgmgmt.ErrInviteLimited):
		return huma.Error429TooManyRequests("Too many invites sent. Try again in an hour.")
	case errors.Is(err, orgmgmt.ErrInvalidPermission):
		return huma.Error400BadRequest("Unknown permission: " + httpx.ErrDetail(err, orgmgmt.ErrInvalidPermission))
	case errors.Is(err, orgmgmt.ErrNotInvited):
		return huma.Error409Conflict("This member has no pending invite.")
	case errors.Is(err, orgmgmt.ErrSelfEdit):
		return huma.Error409Conflict("You can't change your own membership. Ask another owner.")
	case errors.Is(err, orgmgmt.ErrLastOwner):
		return huma.Error409Conflict("An organization needs at least one owner. Make someone else an owner first.")
	case errors.Is(err, orgmgmt.ErrUnlicensed):
		return huma.Error403Forbidden("Giving a member permissions of their own needs a license. Give them a role instead, or the installation's operator can add a license on the Station page.")
	case errors.Is(err, orgmgmt.ErrPermissionNotHeld):
		return huma.Error403Forbidden("You can't give or take away access you don't have yourself: " +
			rbac.PermissionLabel(httpx.ErrDetail(err, orgmgmt.ErrPermissionNotHeld)))
	default:
		return err
	}
}
