package notifydelivery

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"

	"github.com/runwisp/station-backend/internal/domain"
)

// An incident channel (PagerDuty) holds state: a failure opens an incident and
// the all-clear must end it. Three things that are fine for a chat channel
// would leave it wrong, and are handled here:
//
//   - A rule that sends the failure but not the all-clear: the all-clear goes
//     to the channel anyway (endingNotifierIDs).
//   - Repeat suppression: a failure right after an all-clear is a new incident,
//     so the all-clear restarts the count, and is never suppressed itself.
//   - A failed send is retried later, by when the opposite event may have gone
//     out: the overtaken one is dropped.

// maxIncidentKey is the longest dedup key PagerDuty takes.
const maxIncidentKey = 255

// opensIncidents reports whether channels of type t open and resolve
// incidents instead of sending messages.
func opensIncidents(t domain.NotifierType) bool { return t == domain.NotifierPagerDuty }

// incident is the key of the problem the event is about. Every failure kind
// one all-clear ends shares it with that all-clear, named by the first of them
// in resolves. A runner is part of it only without a task id: ids are unique.
// Late runs are one problem per runner, as in fingerprint.
func (e deliveryEvent) incident() string {
	problem := string(e.Kind)
	for clear, kinds := range resolves {
		if e.Kind == clear || slices.Contains(kinds, problem) {
			problem = kinds[0]
			break
		}
	}
	subject := cmp.Or(e.TaskID, strings.Trim(e.RunnerID+"/"+e.TaskName, "/"))
	if e.Kind == domain.KindRunLate {
		subject = e.RunnerID
	}
	key := e.OrgID + "/" + problem + "/" + subject
	if len(key) > maxIncidentKey {
		sum := sha256.Sum256([]byte(key))
		return hex.EncodeToString(sum[:])
	}
	return key
}

// endingNotifierIDs returns the channels whose rules send a failure that the
// all-clear kind ends. The failure's severity isn't known here, so the highest
// is assumed: resolving an incident that was never opened does nothing.
func endingNotifierIDs(routes []domain.NotificationRoute, kind domain.NotificationKind, names []string, runnerID string) []string {
	var out []string
	for _, k := range resolves[kind] {
		out = append(out, matchingNotifierIDs(routes, domain.NotificationKind(k), domain.SevError, names, runnerID)...)
	}
	return out
}

// incidentDue reports whether the incident channel n still needs the event: an
// all-clear or a problem, unless a later event overtook it. An all-clear also
// restarts the repeat counts of what it ends.
func (c *Consumer) incidentDue(n domain.Notifier, de deliveryEvent) bool {
	ends, resolved := resolves[de.Kind]
	if !resolved && de.Severity == domain.SevInfo {
		return false
	}
	if !c.dedup.SetIncident(notifyIncidentKey(de.OrgID, n.ID, de.incident()), !resolved, de.OccurredAt, sentMarkerTTL) {
		return false
	}
	for _, k := range ends {
		c.dedup.Uncoalesce(notifyCoalesceKey(de.OrgID, n.ID+"|"+de.incidentFingerprint(k)))
	}
	return true
}

// incidentFingerprint is fingerprint for an incident channel: without the end
// reason, so that an all-clear can name every count it restarts.
func (e deliveryEvent) incidentFingerprint(kind string) string {
	return e.incident() + "|" + kind
}

// notifyIncidentKey names the state of one channel's incident.
func notifyIncidentKey(orgID, notifierID, incident string) string {
	return fmt.Sprintf("notify:incident:%s:%s:%s", orgID, notifierID, incident)
}
