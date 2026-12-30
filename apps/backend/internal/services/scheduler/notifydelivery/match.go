package notifydelivery

import (
	"path"
	"slices"
	"strings"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
)

// matchRoute reports whether a route fires for the given (kind, severity,
// names, runnerID). Empty Kinds = every kind except the opt-in run.started;
// empty MinSeverity = all severities; empty TaskGlob = all tasks, and a runner's
// own events ignore it; empty RunnerIDs = all runners. names is what the event
// is about (eventNames): one of them has to match TaskGlob. A disabled route
// never matches.
func matchRoute(r domain.NotificationRoute, kind domain.NotificationKind, sev domain.Severity, names []string, runnerID string) bool {
	if !r.Enabled || (len(r.RunnerIDs) > 0 && !slices.Contains(r.RunnerIDs, runnerID)) {
		return false
	}
	if len(r.Kinds) == 0 {
		// run.started fires on every execution start, far more often than any
		// other kind. Routes with empty Kinds ("everything") predate it, and
		// letting it through would flood every existing catch-all route the moment
		// it shipped, so it matches only a route that lists it explicitly.
		if kind == domain.KindRunStarted {
			return false
		}
	} else if !slices.Contains(r.Kinds, string(kind)) {
		return false
	}
	if r.MinSeverity != "" {
		if min, ok := severityRank[domain.Severity(r.MinSeverity)]; ok && severityRank[sev] < min {
			return false
		}
	}
	return r.TaskGlob == "" || strings.HasPrefix(string(kind), "runner.") ||
		slices.ContainsFunc(names, func(name string) bool { return matchTaskGlobs(r.TaskGlob, name) })
}

// eventNames is what a rule's task part is matched against: the task or
// check-in and, for a machine's alert, the check-ins it stands in for.
func eventNames(ev msg.NotificationRaisedEvent) []string {
	return append([]string{ev.TaskName}, ev.CheckIns...)
}

// matchTaskGlobs reports whether taskName matches any of the comma-separated
// globs ("web-*, db-*"). A malformed glob matches nothing. A task name is not a
// path: * and ? match a slash in it too, so path.Match sees none.
func matchTaskGlobs(globs, taskName string) bool {
	noSlash := strings.NewReplacer("/", "\x00")
	taskName = noSlash.Replace(taskName)
	for g := range strings.SplitSeq(noSlash.Replace(globs), ",") {
		if ok, err := path.Match(strings.TrimSpace(g), taskName); err == nil && ok {
			return true
		}
	}
	return false
}

// matchingNotifierIDs returns the de-duplicated notifier ids targeted by every
// route that fires for the event, preserving first-seen order.
func matchingNotifierIDs(routes []domain.NotificationRoute, kind domain.NotificationKind, sev domain.Severity, names []string, runnerID string) []string {
	var out []string
	for _, r := range routes {
		if !matchRoute(r, kind, sev, names, runnerID) {
			continue
		}
		for _, id := range r.NotifierIDs {
			if !slices.Contains(out, id) {
				out = append(out, id)
			}
		}
	}
	return out
}
