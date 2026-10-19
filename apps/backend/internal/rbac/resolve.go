package rbac

import (
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/runwisp/station-backend/internal/domain"
)

// scopedPermRe matches a per-resource permission of the form
// "group.[resourceId].verb" (e.g. "tasks.[abc123].run.stop"). The id may be
// any non-empty run of characters except "]"; group and verb use the same
// alphabet as catalog ids.
var scopedPermRe = regexp.MustCompile(`^([a-z]+)\.\[([^\]]+)\]\.` + verbPattern + `$`)

// ScopedGroups are the permission groups whose "group.[id].verb" grants are
// enforced: the id is a task for tasks and logs ("logs.[taskId].read" covers
// that task's runs), a runner for runners. Must match the auth middleware's
// scopedParam; a scoped grant in any other group would save but do nothing.
var ScopedGroups = map[string]bool{"tasks": true, "logs": true, "runners": true}

// ResolvePermissions returns the effective permission set for a member: the
// union of the member's direct permissions and the permissions of each role
// the member holds. The result is deduplicated and sorted.
func ResolvePermissions(member domain.Member, roles []domain.Role) []string {
	roleByID := make(map[string]domain.Role, len(roles))
	for _, r := range roles {
		roleByID[r.ID] = r
	}

	seen := make(map[string]struct{})
	for _, p := range member.Permissions {
		seen[p] = struct{}{}
	}
	for _, rid := range member.Roles {
		if r, ok := roleByID[rid]; ok {
			for _, p := range r.Permissions {
				seen[p] = struct{}{}
			}
		}
	}

	return slices.Sorted(maps.Keys(seen))
}

// ValidatePermission reports whether perm is a recognised pattern: "*"; a
// catalog node ("tasks.run.stop", or a parent such as "tasks.run"); a node
// wildcard ("tasks.*", "tasks.run.*"); a "*.{verb}" wildcard whose verb ends
// some catalog entry; a "{group}.[id].{node}" per-resource grant in a
// ScopedGroups group; or a "runners.[id].tasks.{node}" grant over one
// runner's tasks.
func ValidatePermission(perm string) bool {
	if perm == "*" {
		return true
	}
	if m := runnerTaskPermRe.FindStringSubmatch(perm); m != nil {
		return m[2] == "*" || validNode("tasks."+m[2])
	}
	if m := scopedPermRe.FindStringSubmatch(perm); m != nil {
		// A scoped grant is valid iff something enforces it (ScopedGroups) and
		// its flat "group.verb" is a real catalog node, so "tasks.[id].read"
		// is accepted but "tasks.[id].bogus" and "members.[id].read" are not.
		return ScopedGroups[m[1]] && validNode(m[1]+"."+m[3])
	}
	if verb, ok := strings.CutPrefix(perm, "*."); ok {
		for _, sp := range SystemPermissions {
			if strings.HasSuffix(sp.ID, "."+verb) {
				return true
			}
		}
		return false
	}
	return validNode(perm)
}

// validNode reports whether id names a catalog entry or a parent of some
// (with a dot: a bare group is no grant), or is such a node, or a group,
// followed by ".*".
func validNode(id string) bool {
	node, wild := strings.CutSuffix(id, ".*")
	if !wild && !strings.Contains(id, ".") {
		return false
	}
	for _, sp := range SystemPermissions {
		if sp.ID == node || strings.HasPrefix(sp.ID, node+".") {
			return true
		}
	}
	return false
}
