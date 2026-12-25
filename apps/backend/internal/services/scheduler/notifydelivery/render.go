package notifydelivery

import (
	"cmp"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/runwisp/station-backend/internal/checkin"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/notifyx"
)

// deliveryEvent is the consumer's internal, fully-derived view of one raised
// notification: the wire event plus the computed kind + severity.
type deliveryEvent struct {
	OrgID       string
	Kind        domain.NotificationKind
	Severity    domain.Severity
	TaskID      string
	TaskName    string
	ExecutionID string
	EventID     string // see msg.NotificationRaisedEvent.EventID
	RunnerID    string
	Detail      string // free-text body for explicit-Kind events
	Status      string
	EndReason   string
	ExitCode    *int
	OccurredAt  time.Time
}

// fingerprint is the coalescing key fragment: two events sharing it fold
// together. Mirrors the daemon's kind|task|reason shape, keyed on the task
// id: names are unique per runner only, so two runners' same-named tasks
// must not fold. TaskName covers an event without an id, and a runner event
// (no task) is keyed by its runner so distinct runners never fold. So is
// run.late: what holds one run up tends to hold up every run on the runner.
func (e deliveryEvent) fingerprint() string {
	if e.Kind == domain.KindRunLate {
		return string(e.Kind) + "|" + e.RunnerID + "|" + e.EndReason
	}
	return string(e.Kind) + "|" + cmp.Or(e.TaskID, e.TaskName, e.RunnerID) + "|" + e.EndReason
}

// title renders the one-line headline for the event's kind. A task is named
// runner/task, as everywhere users see it: task names repeat across runners,
// and "sitemap-gen failed" doesn't say which machine to look at.
func (e deliveryEvent) title() string {
	name, on := e.TaskName, ""
	switch {
	case name != "" && e.RunnerID != "":
		name = e.RunnerID + "/" + name
	case name == "":
		name = "Task"
		if e.RunnerID != "" {
			on = " on " + e.RunnerID
		}
	}
	switch {
	case e.EndReason != checkin.Closed:
	case e.Kind == domain.KindCheckInRecovered:
		return "Check-in " + e.TaskName + " alert closed"
	case e.Kind == domain.KindMachineRecovered:
		return "Machine " + e.TaskName + " alert closed"
	}
	switch e.Kind {
	case domain.KindCheckInFailed:
		return "Check-in " + e.TaskName + " failed"
	case domain.KindCheckInMissed:
		return "Check-in " + e.TaskName + " missed a ping"
	case domain.KindCheckInRecovered:
		return "Check-in " + e.TaskName + " is back on time"
	case domain.KindMachineMissed:
		return "Machine " + e.TaskName + " stopped pinging"
	case domain.KindMachineRecovered:
		return "Machine " + e.TaskName + " is pinging again"
	case domain.KindRunnerOffline:
		return "Runner " + e.RunnerID + " is offline"
	case domain.KindRunnerOnline:
		return "Runner " + e.RunnerID + " is back online"
	case domain.KindRunnerTokenExpiring:
		return "Runner " + e.RunnerID + " token expires soon"
	case domain.KindRunMissed:
		return name + " missed a run" + on
	case domain.KindRunQueueFull:
		return name + " skipped a run" + on + ": queue full"
	case domain.KindRunLate:
		return name + " hasn't started" + on
	case domain.KindRunLongRunning:
		return name + " is still running" + on
	case domain.KindRunStarted:
		return name + " started" + on
	case domain.KindServiceFatal:
		return name + " service failed" + on
	case domain.KindServiceDegraded:
		return name + " service degraded" + on
	case domain.KindServiceRecovered:
		return name + " service recovered" + on
	case domain.KindRunRecovered:
		return name + " recovered" + on
	case domain.KindRunSucceeded:
		return name + " succeeded" + on
	case domain.KindRunFailed:
		return name + " failed" + on
	case domain.KindRunTimeout:
		return name + " timed out" + on
	case domain.KindRunStopped:
		return name + " stopped" + on
	case domain.KindRunCrashed:
		return name + " crashed" + on
	default:
		return name + ": " + string(e.Kind) + on
	}
}

// summary is what happened beyond the title: the detail and an
// "Exit code 1 · timeout" line. The status itself is left out: the title
// already says it. The inbox stores only this, since its row shows the time,
// the repeat count and the link itself.
func (e deliveryEvent) summary() []string {
	var lines, outcome []string
	switch {
	case e.Detail == "":
	case e.Kind == domain.KindCheckInFailed: // "Machine web-1 · Exit code 2"
		outcome = append(outcome, e.Detail)
	default:
		lines = append(lines, e.Detail)
	}
	// Exit code 0 says nothing the title doesn't.
	if e.ExitCode != nil && *e.ExitCode != 0 {
		outcome = append(outcome, fmt.Sprintf("Exit code %d", *e.ExitCode))
	}
	// The Detail of these says why in words.
	if e.EndReason != "" && e.EndReason != checkin.Closed && e.Kind != domain.KindRunLate {
		outcome = append(outcome, strings.NewReplacer("-", " ", "_", " ").Replace(e.EndReason))
	}
	if len(outcome) > 0 {
		lines = append(lines, strings.Join(outcome, " · "))
	}
	return lines
}

// render builds an outbound message, which channels adapt to their wire format:
// the summary, when it happened, a repeat count, and the link. count is the
// number of occurrences folded into this delivery (1 = first/only); dashURL is
// the dashboard base for the link (empty disables it).
func (e deliveryEvent) render(count int, dashURL string) notifyx.Message {
	lines := e.summary()
	if !e.OccurredAt.IsZero() {
		lines = append(lines, e.OccurredAt.UTC().Format("Mon 2 Jan 2006, 15:04:05 MST"))
	}
	if count > 1 {
		lines = append(lines, fmt.Sprintf("Happened %d times recently; repeats are grouped into one alert.", count))
	}
	_, resolved := resolves[e.Kind]
	m := notifyx.Message{
		Title: e.title(), Text: strings.Join(lines, "\n"), LinkLabel: "View run",
		Event: notifyx.Event{
			ID: e.EventID, Kind: string(e.Kind), Severity: e.Severity, OccurredAt: e.OccurredAt, Count: count,
			OrgID: e.OrgID, RunnerID: e.RunnerID, TaskID: e.TaskID, RunID: e.ExecutionID,
			ExitCode: e.ExitCode, EndReason: e.EndReason, Detail: e.Detail, Link: e.executionLink(dashURL),
		},
		Incident: e.incident(), Resolved: resolved,
	}
	if m.Event.Link == "" {
		m.LinkLabel, m.Event.Link = "View check-ins", e.checkInLink(dashURL)
	}
	// A check-in event's TaskName is its check-in or, for the machine kinds,
	// its machine.
	switch {
	case e.Kind == domain.KindMachineMissed || e.Kind == domain.KindMachineRecovered:
		m.Event.Machine = e.TaskName
	case strings.HasPrefix(string(e.Kind), "checkin."):
		m.Event.CheckIn = e.TaskName
	default:
		m.Event.TaskName = e.TaskName
	}
	return m
}

// executionLink builds the dashboard deep link to the execution detail page,
// matching the dash route /tasks/{taskId}/runs/{runId}. The dashboard shows
// the user's active org, so ?org= names the run's org and the dashboard
// switches to it first. Returns "" when the base URL or required ids are absent.
func (e deliveryEvent) executionLink(dashURL string) string {
	if dashURL == "" || e.TaskID == "" || e.ExecutionID == "" {
		return ""
	}
	link := strings.TrimRight(dashURL, "/") + "/tasks/" + url.PathEscape(e.TaskID) + "/runs/" + url.PathEscape(e.ExecutionID)
	if e.OrgID != "" {
		link += "?org=" + url.QueryEscape(e.OrgID)
	}
	return link
}

// checkInLink is the dashboard link to a check-in event's check-in (route
// /check-ins/{name}), or the list of its machine's, "" for other events or
// without a base URL.
func (e deliveryEvent) checkInLink(dashURL string) string {
	if dashURL == "" || e.TaskName == "" || !strings.HasPrefix(string(e.Kind), "checkin.") {
		return ""
	}
	path, q := "/check-ins/"+url.PathEscape(e.TaskName), url.Values{}
	if e.Kind == domain.KindMachineMissed || e.Kind == domain.KindMachineRecovered {
		path = "/check-ins"
		q.Set("machine", e.TaskName)
	}
	if e.OrgID != "" {
		q.Set("org", e.OrgID)
	}
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	return strings.TrimRight(dashURL, "/") + path
}
