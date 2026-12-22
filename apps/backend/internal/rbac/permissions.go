package rbac

import (
	"strings"

	"github.com/runwisp/station-backend/internal/domain"
)

// SystemPermissions is the catalog of permission IDs the platform recognizes,
// mirrored in packages/station-common/src/permissions.ts. IDs are a
// hierarchy: a grant covers every ID below it ("tasks.run" covers
// "tasks.run.stop"), so the parents in ParentLabels are grants too. Routes
// always require a leaf.
var SystemPermissions = []domain.Permission{
	{ID: "org.read", Label: "View organization settings", Group: "Organization"},
	{ID: "org.manage.settings", Label: "Change organization settings", Group: "Organization"},
	{ID: "org.manage.roles", Label: "Create, edit and delete roles", Group: "Organization"},
	{ID: "org.manage.tokens", Label: "Create and revoke API tokens", Group: "Organization"},
	{ID: "org.manage.audit", Label: "Read and export the audit log", Group: "Organization"},
	{ID: "members.read", Label: "View members and roles", Group: "Members"},
	{ID: "members.manage.invite", Label: "Invite members", Group: "Members"},
	{ID: "members.manage.edit", Label: "Change members' roles and permissions", Group: "Members"},
	{ID: "members.manage.remove", Label: "Remove members and cancel invites", Group: "Members"},
	{ID: "tasks.read", Label: "View tasks and runs", Group: "Tasks"},
	{ID: "tasks.manage.create", Label: "Create tasks", Group: "Tasks"},
	{ID: "tasks.manage.edit", Label: "Edit tasks", Group: "Tasks"},
	{ID: "tasks.manage.delete", Label: "Delete tasks", Group: "Tasks"},
	{ID: "tasks.run.start", Label: "Start runs and services", Group: "Runs"},
	{ID: "tasks.run.inputs", Label: "Choose input values", Group: "Runs"},
	{ID: "tasks.run.stop", Label: "Stop runs and services", Group: "Runs"},
	{ID: "tasks.run.restart", Label: "Restart services", Group: "Runs"},
	{ID: "tasks.run.delete", Label: "Delete and restore runs", Group: "Runs"},
	{ID: "logs.read", Label: "View logs", Group: "Logs"},
	{ID: "runners.read", Label: "View runners", Group: "Runners"},
	{ID: "runners.manage.create", Label: "Create runners", Group: "Runners"},
	{ID: "runners.manage.edit", Label: "Edit runners", Group: "Runners"},
	{ID: "runners.manage.delete", Label: "Delete runners", Group: "Runners"},
	{ID: "runners.manage.tokens", Label: "Create and revoke runner tokens", Group: "Runners"},
	{ID: "runners.manage.restart", Label: "Restart daemons", Group: "Runners"},
	{ID: "runners.manage.upgrade", Label: "Upgrade daemons", Group: "Runners"},
	{ID: "checkins.read", Label: "View check-ins", Group: "Check-ins"},
	{ID: "checkins.manage.edit", Label: "Set up, edit and disable check-ins", Group: "Check-ins"},
	{ID: "checkins.manage.delete", Label: "Delete check-ins", Group: "Check-ins"},
	{ID: "checkins.manage.key", Label: "Rotate the ping key", Group: "Check-ins"},
	{ID: "notifications.read", Label: "View notifications", Group: "Notifications"},
	{ID: "notifications.manage.channels", Label: "Manage notification channels", Group: "Notifications"},
	{ID: "notifications.manage.rules", Label: "Manage routing rules", Group: "Notifications"},
}

// ParentLabels names the catalog's inner nodes, each a grant of every
// permission below it.
var ParentLabels = map[string]string{
	"org.manage":           "Manage organization",
	"members.manage":       "Manage members",
	"tasks.manage":         "Manage tasks",
	"tasks.run":            "Control runs",
	"runners.manage":       "Manage runners",
	"checkins.manage":      "Manage check-ins",
	"notifications.manage": "Manage notifications",
}

// PermissionLabel names a permission for people: the catalog label of a
// literal entry ("Invite members") or of a parent ("Manage members", also
// for "members.manage.*"), "Owner (every permission)" for `*`, and "every
// Tasks permission" for a group wildcard. Anything else (a per-task
// or per-runner grant) comes back as its id, which names the resource.
func PermissionLabel(perm string) string {
	if perm == "*" {
		return "Owner (every permission)"
	}
	node, wild := strings.CutSuffix(perm, ".*")
	for _, sp := range SystemPermissions {
		if sp.ID == perm {
			return sp.Label
		}
	}
	if l, ok := ParentLabels[node]; ok {
		return l
	}
	if wild && !strings.Contains(node, ".") {
		for _, sp := range SystemPermissions {
			if strings.HasPrefix(sp.ID, node+".") {
				return "every " + sp.Group + " permission"
			}
		}
	}
	return perm
}
