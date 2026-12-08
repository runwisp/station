package notifydelivery

import (
	"path"
	"slices"

	"github.com/runwisp/station-backend/internal/domain"
)

// matchRoute reports whether a route fires for the given (kind, severity,
// taskName, runnerID). Empty Kinds = every kind except the opt-in run.started;
// empty MinSeverity = all severities; empty TaskGlob = all tasks; empty
// RunnerID = all runners. A disabled route never matches.
func matchRoute(r domain.NotificationRoute, kind domain.NotificationKind, sev domain.Severity, taskName, runnerID string) bool {
	if !r.Enabled || (r.RunnerID != "" && r.RunnerID != runnerID) {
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
	if r.TaskGlob != "" {
		ok, err := path.Match(r.TaskGlob, taskName)
		if err != nil || !ok {
			return false
		}
	}
	return true
}

// matchingNotifierIDs returns the de-duplicated notifier ids targeted by every
// route that fires for the event, preserving first-seen order.
func matchingNotifierIDs(routes []domain.NotificationRoute, kind domain.NotificationKind, sev domain.Severity, taskName, runnerID string) []string {
	seen := map[string]struct{}{}
	var out []string
	for _, r := range routes {
		if !matchRoute(r, kind, sev, taskName, runnerID) {
			continue
		}
		for _, id := range r.NotifierIDs {
			if _, dup := seen[id]; dup {
				continue
			}
			seen[id] = struct{}{}
			out = append(out, id)
		}
	}
	return out
}
