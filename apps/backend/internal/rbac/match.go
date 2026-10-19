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

// TaskScope returns what granted lets the caller do required ("tasks.verb")
// on through scoped grants: the tasks of "tasks.[id].verb" grants and the
// runners of "runners.[id].tasks.verb" grants (wildcards and parents
// included). nil
// when granted holds required globally, so nothing needs narrowing.
func TaskScope(granted []string, required string) *domain.TaskScope {
	if HasPermission(granted, required) {
		return nil
	}
	scope := &domain.TaskScope{}
	for _, p := range granted {
		if m := taskPermRe.FindStringSubmatch(p); m != nil && Match("tasks."+m[2], required) {
			scope.TaskIDs = append(scope.TaskIDs, m[1])
		}
		if m := runnerTaskPermRe.FindStringSubmatch(p); m != nil && Match("tasks."+m[2], required) {
			scope.RunnerIDs = append(scope.RunnerIDs, m[1])
		}
	}
	return scope
}

// logPermRe matches a grant on one task's logs: "logs.[taskId].verb" or
// "logs.[taskId].*".
var logPermRe = regexp.MustCompile(`^logs\.\[([^\]]+)\]\.` + verbPattern + `$`)

// LogReadTasks returns whose logs granted lets the caller read: every
// task's (all) when it holds "logs.read", otherwise the tasks of its
// "logs.[id].read" grants (wildcard verbs included).
func LogReadTasks(granted []string) (all bool, taskIDs []string) {
	if HasPermission(granted, "logs.read") {
		return true, nil
	}
	for _, p := range granted {
		if m := logPermRe.FindStringSubmatch(p); m != nil && Match("logs."+m[2], "logs.read") {
			taskIDs = append(taskIDs, m[1])
		}
	}
	return false, taskIDs
}

// runnerPermRe matches a grant on one runner: "runners.[runnerId].verb" or
// "runners.[runnerId].*". A "runners.[id].tasks.verb" grant matches too, but
// never satisfies "runners.read".
var runnerPermRe = regexp.MustCompile(`^runners\.\[([^\]]+)\]\.` + verbPattern + `$`)

// NotificationScope returns which inbox rows granted lets the caller read: a
// task's need "tasks.read" on it (TaskScope), a runner's without a task need
// "runners.read" on it (globally or a "runners.[id].read" grant). nil when
// granted reads every task and runner, so nothing needs narrowing.
func NotificationScope(granted []string) *domain.NotificationScope {
	s := &domain.NotificationScope{
		Tasks:      TaskScope(granted, "tasks.read"),
		AllRunners: HasPermission(granted, "runners.read"),
	}
	if s.Tasks == nil && s.AllRunners {
		return nil
	}
	if !s.AllRunners {
		for _, p := range granted {
			if m := runnerPermRe.FindStringSubmatch(p); m != nil && Match("runners."+m[2], "runners.read") {
				s.RunnerIDs = append(s.RunnerIDs, m[1])
			}
		}
	}
	return s
}
