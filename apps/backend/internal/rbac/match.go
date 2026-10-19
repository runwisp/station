package rbac

import (
	"regexp"
	"strings"

	"github.com/runwisp/station-backend/internal/domain"
)

// Match reports whether perm satisfies the glob pattern. Supported forms:
//
//	"*"          matches anything
//	"tasks.*"    prefix match: tasks., tasks.read, tasks.foo.bar
//	"*.read"     suffix match: x.read, foo.bar.read
//	"tasks.run"  itself and everything below it: tasks.run.stop
//
// A `*` in any other position is treated literally (we don't need full glob).
func Match(pattern, perm string) bool {
	switch {
	case pattern == "*":
		return true
	case strings.HasSuffix(pattern, ".*"):
		prefix := strings.TrimSuffix(pattern, "*")
		return strings.HasPrefix(perm, prefix)
	case strings.HasPrefix(pattern, "*."):
		suffix := strings.TrimPrefix(pattern, "*")
		return strings.HasSuffix(perm, suffix)
	default:
		return pattern == perm || strings.HasPrefix(perm, pattern+".")
	}
}

// verbPattern is the part of a permission after its group (and scope): a
// catalog path ("read", "run.stop"), optionally ending in a wildcard
// ("run.*"), or a bare "*".
const verbPattern = `((?:[a-zA-Z0-9_-]+\.)*(?:[a-zA-Z0-9_-]+|\*))`

// runnerTaskPermRe matches a grant over every task of one runner:
// "runners.[runnerId].tasks.verb" or "runners.[runnerId].tasks.*".
var runnerTaskPermRe = regexp.MustCompile(`^runners\.\[([^\]]+)\]\.tasks\.` + verbPattern + `$`)

// IsRunnerTaskPermission reports whether perm is a runner-scoped task grant.
func IsRunnerTaskPermission(perm string) bool {
	return runnerTaskPermRe.MatchString(perm)
}

// ValidScopeID reports whether id, taken from a request path, can stand inside
// a scoped permission's brackets. A "]" or "[" would end the brackets early,
// so "A].x" could match a prefix grant on "A"; a "*" has no place in an ID.
func ValidScopeID(id string) bool {
	return id != "" && !strings.ContainsAny(id, "[]*")
}

// RunnerTaskPermission turns a "tasks.verb" requirement into the
// "runners.[runnerID].tasks.verb" grant that satisfies it for that runner.
func RunnerTaskPermission(runnerID, taskPerm string) string {
	return "runners.[" + runnerID + "]." + taskPerm
}

// HasPermission returns true if any pattern in `granted` matches `required`.
//
// A runner-scoped task permission is held through the global task permission
// or a runner-scoped task grant, never through the runners group: "runners.*"
// and "runners.[id].*" prefix-match it, but cover the runner, not the tasks
// on it. Letting "runners.[id].*" through would let its holder mint a token,
// role or invite with "runners.[id].tasks.*" (requireHeld asks this function).
func HasPermission(granted []string, required string) bool {
	if m := runnerTaskPermRe.FindStringSubmatch(required); m != nil {
		if matchAny(granted, "tasks."+m[2]) {
			return true
		}
		for _, p := range granted {
			if IsRunnerTaskPermission(p) && Match(p, required) {
				return true
			}
		}
		return false
	}
	return matchAny(granted, required)
}

func matchAny(granted []string, required string) bool {
	for _, p := range granted {
		if Match(p, required) {
			return true
		}
	}
	return false
}

// taskPermRe matches a grant on one task: "tasks.[taskId].verb" or
// "tasks.[taskId].*".
var taskPermRe = regexp.MustCompile(`^tasks\.\[([^\]]+)\]\.` + verbPattern + `$`)

