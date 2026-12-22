package middleware

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/rbac"
)

// Operation metadata keys read by the Permissions middleware. Set them on a
// huma.Operation to opt in/out of authentication and permission checks.
const (
	// MetaPublic = bool: when true, the endpoint is reachable without a
	// session. Used by signup/login/healthz.
	MetaPublic = "public"
	// MetaPermissions = []string: the caller's session must hold at least
	// one matching permission for each entry, evaluated against the
	// permissions the session holds in the route's organization.
	MetaPermissions = "permissions"
	// MetaRequireActiveOrg = bool: when true (or implied by an {orgId} path
	// parameter), the request is scoped to an organization: {orgId}, or the
	// session's active organization when the path names none. The caller
	// must be a member of it (see ForOrg).
	MetaRequireActiveOrg = "requireActiveOrg"
	// MetaScopedList = bool: an org-wide list (or bulk) route over tasks or
	// executions. A caller missing a required "tasks.verb" globally but holding
	// it scoped to some tasks or runners passes, with that scope in the
	// context (TaskScopeFrom); the handler narrows its result to it.
	MetaScopedList = "scopedList"
)

type taskScopeKey struct{}

// TaskScopeFrom returns the scope a MetaScopedList route narrows to; nil when
// the caller holds the permission globally.
func TaskScopeFrom(ctx context.Context) *domain.TaskScope {
	s, _ := ctx.Value(taskScopeKey{}).(*domain.TaskScope)
	return s
}

// ErrNotMember refuses a session for an organization its user doesn't belong
// to (or an API token for any organization but its own).
var ErrNotMember = errors.New("middleware: not a member of this organization")

// TaskRunners resolves the runner a task belongs to, so a runner-scoped task
// grant can authorize /tasks/{taskId} routes. Satisfied by *taskmgmt.Service.
type TaskRunners interface {
	TaskRunnerID(ctx context.Context, orgID, taskID string) (string, error)
}

// ExecutionTasks resolves the task of one runner's execution, so a task-scoped
// grant ("tasks.[id].run.start", "logs.[id].read") can authorize the run routes,
// which name {runnerId} and {runId} but no {taskId}. An execution of another
// runner is an error. RunnerTaskID resolves the {taskId} of the dispatch
// route, which may name the task by id or by its name on {runnerId}.
// Satisfied by *dispatchmgmt.Service.
type ExecutionTasks interface {
	ExecutionTaskID(ctx context.Context, orgID, runnerID, executionID string) (string, error)
	RunnerTaskID(ctx context.Context, orgID, runnerID, ref string) (string, error)
}

// OrgPermissions resolves a user's permissions in one organization from their
// membership and its roles. member=false when they don't belong to it.
// Satisfied by *authsvc.Service.
type OrgPermissions interface {
	MemberPermissions(ctx context.Context, userID, orgID string) (perms []string, member bool, err error)
}

// ForOrg returns sess scoped to orgID, with the permissions its user holds
// there. A session keeps one active organization (the dashboard's default),
// but every org route names its org in the path, and two browser tabs on two
// orgs share one cookie: so a request for another org the user belongs to is
// authorized by that membership, not refused.
//
// The membership is read on every request, the active org's too. The
// permissions cached in the session are a snapshot: a sign-in, an org switch
// or a password change that read them just before the user was removed or
// demoted writes them back after, and nothing would clear them again. An API
// token keeps only the grants its creator still holds in its org.
// ponytail: three small reads per org request; cache per (user, org) with a
// membership version if that ever shows up in profiles.
func ForOrg(ctx context.Context, orgs OrgPermissions, sess core.Session, orgID string) (core.Session, error) {
	if orgID == "" || (sess.APIToken && sess.ActiveOrgID != orgID) {
		return sess, ErrNotMember
	}
	if orgs == nil {
		if sess.ActiveOrgID == orgID {
			return sess, nil
		}
		return sess, ErrNotMember
	}
	perms, member, err := orgs.MemberPermissions(ctx, sess.UserID, orgID)
	if err != nil {
		return sess, err
	}
	if !member {
		return sess, ErrNotMember
	}
	if sess.APIToken {
		sess.Permissions = slices.DeleteFunc(slices.Clone(sess.Permissions), func(p string) bool {
			return !rbac.HasPermission(perms, p)
		})
		return sess, nil
	}
	sess.ActiveOrgID = orgID
	sess.Permissions = perms
	return sess, nil
}

// OrgScope is ForOrg as middleware for the org routes served outside huma
// (the SSE streams): it narrows the request's session to the org orgParam
// reads from the path. A session that can't be narrowed (not a member, or
// the membership read failed) is dropped, so the route's own check refuses
// it: passed through unchanged, its cached active org and permissions are
// the stale snapshot ForOrg warns about.
func OrgScope(orgs OrgPermissions, orgParam func(*http.Request) string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if sess, ok := SessionFromContext(r.Context()); ok {
				if narrowed, err := ForOrg(r.Context(), orgs, sess, orgParam(r)); err == nil {
					r = r.WithContext(WithSession(r.Context(), narrowed))
				} else {
					r = r.WithContext(WithoutSession(r.Context()))
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// Permissions returns a huma middleware that enforces session, organization
// and permission requirements declared on each Operation's Metadata. Default
// behaviour for an operation with no metadata is "require an authenticated
// session": opt out with MetaPublic.
func Permissions(api huma.API, tasks TaskRunners, runs ExecutionTasks, orgs OrgPermissions) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		op := ctx.Operation()
		meta := op.Metadata

		if meta[MetaPublic] == true {
			next(ctx)
			return
		}

		sess, ok := SessionFromContext(ctx.Context())
		if !ok {
			_ = huma.WriteErr(api, ctx, 401, "You are not signed in.")
			return
		}

		needOrg := meta[MetaRequireActiveOrg] == true
		orgID := ctx.Param("orgId")
		if sess.APIToken && orgID == "" {
			_ = huma.WriteErr(api, ctx, 403, "API tokens only work on organization endpoints.")
			return
		}
		if orgID != "" {
			needOrg = true
		}
		if needOrg {
			if orgID == "" {
				orgID = sess.ActiveOrgID
			}
			narrowed, err := ForOrg(ctx.Context(), orgs, sess, orgID)
			switch {
			case errors.Is(err, ErrNotMember):
				_ = huma.WriteErr(api, ctx, 403, "You are not a member of this organization.")
				return
			case errors.Is(err, core.ErrOrgDeleted):
				_ = huma.WriteErr(api, ctx, 410, "This organization has been deleted.")
				return
			case err != nil:
				_ = huma.WriteErr(api, ctx, 500, "Couldn't load your permissions for this organization.")
				return
			}
			sess = narrowed
			// Handlers read the session too (e.g. who may grant what), so
			// they see the org-scoped one.
			ctx = huma.WithContext(ctx, WithSession(ctx.Context(), sess))
		}

		perms, _ := meta[MetaPermissions].([]string)
		for _, p := range perms {
			if Permitted(ctx.Context(), tasks, runs, sess, p, ctx.Param) {
				continue
			}
			if meta[MetaScopedList] == true && strings.HasPrefix(p, "tasks.") {
				if scope := rbac.TaskScope(sess.Permissions, p); !scope.Empty() {
					ctx = huma.WithContext(ctx, context.WithValue(ctx.Context(), taskScopeKey{}, scope))
					continue
				}
			}
			_ = huma.WriteErr(api, ctx, 403, "You don't have permission to do this. It needs: "+rbac.PermissionLabel(p))
			return
		}

		next(ctx)
	}
}

// Permitted reports whether sess (already scoped to its org, see ForOrg)
// holds required on a route whose path parameters param returns: globally,
// through a grant scoped to the route's resource ("tasks.[id].read" on
// /tasks/{taskId}, or on a run of that task), or through a runner-scoped task
// grant. tasks and runs may be nil (that lookup is then skipped).
func Permitted(ctx context.Context, tasks TaskRunners, runs ExecutionTasks, sess core.Session, required string, param func(string) string) bool {
	group, _, _ := strings.Cut(required, ".")
	name, scoped := scopedParam[group]
	resourceID := ""
	if scoped {
		resourceID = param(name)
	}
	if permitted(sess.Permissions, required, resourceID) {
		return true
	}
	if group == "tasks" && runnerTaskPermitted(ctx, tasks, sess.Permissions, sess.ActiveOrgID, required, param) {
		return true
	}
	if name == "taskId" && resourceID != "" && taskByNamePermitted(ctx, runs, sess, group, required, resourceID, param) {
		return true
	}
	return name == "taskId" && resourceID == "" && runTaskPermitted(ctx, runs, sess, group, required, param)
}

// scopedParam maps a permission group to the path param carrying that
// resource's id, so a "group.[id].verb" grant can satisfy a "group.verb"
// requirement on a route scoped to that id (e.g. GET /tasks/{taskId}). Log
// grants are per task. rbac.ValidatePermission accepts scoped grants only for
// these groups (rbac.ScopedGroups), so extend both together.
var scopedParam = map[string]string{
	"tasks":   "taskId",
	"logs":    "taskId",
	"runners": "runnerId",
}

// runTaskPermitted reports whether a grant scoped to the task of the route's
// run ({runnerId}/{runId}) satisfies required. The lookup only runs for
// callers holding some grant scoped in required's group.
func runTaskPermitted(ctx context.Context, runs ExecutionTasks, sess core.Session, group, required string, param func(string) string) bool {
	runnerID, runID := param("runnerId"), param("runId")
	if runs == nil || runnerID == "" || runID == "" || !hasScopedGrant(sess.Permissions, group) {
		return false
	}
	taskID, err := runs.ExecutionTaskID(ctx, sess.ActiveOrgID, runnerID, runID)
	if err != nil {
		return false
	}
	return permitted(sess.Permissions, required, taskID)
}

// taskByNamePermitted reports whether a grant scoped to the task a
// /runners/{runnerId}/tasks/{taskId} route names by its name satisfies
// required. The lookup only runs for callers holding some grant scoped in
// required's group.
func taskByNamePermitted(ctx context.Context, runs ExecutionTasks, sess core.Session, group, required, ref string, param func(string) string) bool {
	runnerID := param("runnerId")
	if runs == nil || runnerID == "" || !hasScopedGrant(sess.Permissions, group) {
		return false
	}
	taskID, err := runs.RunnerTaskID(ctx, sess.ActiveOrgID, runnerID, ref)
	if err != nil || taskID == ref {
		return false
	}
	return permitted(sess.Permissions, required, taskID)
}

func hasScopedGrant(granted []string, group string) bool {
	return slices.ContainsFunc(granted, func(p string) bool { return strings.HasPrefix(p, group+".[") })
}

// runnerTaskPermitted reports whether a "runners.[<id>].tasks.verb" grant
// satisfies the "tasks.verb" requirement on this route. The runner comes from
// {runnerId} (the services behind those routes reject a task or execution of
// another runner) or else from {taskId}'s owning runner. The lookup only runs
// for callers that hold a runner-scoped task grant at all.
func runnerTaskPermitted(ctx context.Context, tasks TaskRunners, granted []string, orgID, required string, param func(string) string) bool {
	if !slices.ContainsFunc(granted, rbac.IsRunnerTaskPermission) {
		return false
	}
	runnerID := param("runnerId")
	if runnerID == "" {
		taskID := param("taskId")
		if taskID == "" || tasks == nil {
			return false
		}
		id, err := tasks.TaskRunnerID(ctx, orgID, taskID)
		if err != nil {
			return false
		}
		runnerID = id
	}
	if !rbac.ValidScopeID(runnerID) {
		return false
	}
	return rbac.HasPermission(granted, rbac.RunnerTaskPermission(runnerID, required))
}

// PathIDs is Permitted's param for a check on a task and a runner that don't
// come from the route's own path; "" leaves one out.
func PathIDs(taskID, runnerID string) func(string) string {
	return func(name string) string {
		switch name {
		case "taskId":
			return taskID
		case "runnerId":
			return runnerID
		}
		return ""
	}
}

// permitted reports whether granted satisfies the required permission, either
// globally (the normal glob check) or (failing that) via a per-resource
// grant for resourceID (the id from the route's path param). resourceID is ""
// when the route isn't scoped to a single resource of required's group.
func permitted(granted []string, required, resourceID string) bool {
	if rbac.HasPermission(granted, required) {
		return true
	}
	scoped, ok := scopedPermission(required, resourceID)
	return ok && rbac.HasPermission(granted, scoped)
}

// scopedPermission turns a "group.verb" requirement ("tasks.run.stop") into
// the "group.[resourceID].verb" grant that would satisfy it for this resource
// ("tasks.[id].run.stop"), and reports whether that's applicable: it needs a
// non-empty resourceID.
func scopedPermission(required, resourceID string) (string, bool) {
	if !rbac.ValidScopeID(resourceID) {
		return "", false
	}
	group, verb, ok := strings.Cut(required, ".")
	if !ok || group == "" || verb == "" || strings.ContainsAny(verb, "[]") {
		return "", false
	}
	return group + ".[" + resourceID + "]." + verb, true
}

// Needs is the operation Metadata of a route whose caller must hold perm.
func Needs(perm string) map[string]any {
	return map[string]any{MetaPermissions: []string{perm}}
}

// NeedsActiveOrg is Needs for a route that also requires an active org.
func NeedsActiveOrg(perm string) map[string]any {
	return map[string]any{MetaPermissions: []string{perm}, MetaRequireActiveOrg: true}
}

// NeedsScoped is Needs for a MetaScopedList route.
func NeedsScoped(perm string) map[string]any {
	return map[string]any{MetaPermissions: []string{perm}, MetaScopedList: true}
}

// Public is the operation Metadata of a route anyone may call.
func Public() map[string]any { return map[string]any{MetaPublic: true} }
