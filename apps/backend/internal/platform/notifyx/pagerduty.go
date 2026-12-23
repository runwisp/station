package notifyx

import (
	"cmp"
	"context"
	"fmt"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
)

// pagerDutyEndpoints is the Events API v2 of each service region (a var so
// tests can point it at a local sink).
var pagerDutyEndpoints = map[string]string{
	"us": "https://events.pagerduty.com/v2/enqueue",
	"eu": "https://events.eu.pagerduty.com/v2/enqueue",
}

var pagerDutySeverity = map[domain.Severity]string{domain.SevError: "error", domain.SevWarn: "warning"}

// maxPagerDutySummary is the longest summary PagerDuty takes.
const maxPagerDutySummary = 1024

// deliverPagerDuty opens the message's incident, or resolves it. PagerDuty
// folds a repeat into the open one by its dedup key, and ignores a resolve
// for a key that has none open.
func (s *Sender) deliverPagerDuty(ctx context.Context, n domain.Notifier, fields map[string]string, m Message) error {
	key, endpoint := fields["routing_key"], pagerDutyEndpoints[cmp.Or(fields["region"], "us")]
	if key == "" || endpoint == "" {
		return fmt.Errorf("pagerduty %s: missing routing_key or unknown region", n.ID)
	}
	if m.Resolved {
		return s.postJSON(ctx, endpoint, map[string]any{
			"routing_key": key, "event_action": "resolve", "dedup_key": m.Incident,
		}, nil)
	}
	e := m.Event
	payload := map[string]any{
		"summary":  truncate(m.Title, maxPagerDutySummary),
		"source":   cmp.Or(e.RunnerID, e.Machine, e.CheckIn, "RunWisp Station"),
		"severity": cmp.Or(pagerDutySeverity[e.Severity], "info"),
		"class":    e.Kind,
		"custom_details": struct {
			Body string `json:"body"`
			Event
		}{m.Body(), e},
	}
	if c := cmp.Or(e.TaskName, e.CheckIn); c != "" {
		payload["component"] = c
	}
	if !e.OccurredAt.IsZero() {
		payload["timestamp"] = e.OccurredAt.Format(time.RFC3339Nano)
	}
	event := map[string]any{
		"routing_key": key, "event_action": "trigger", "dedup_key": m.Incident,
		"client": "RunWisp Station", "payload": payload,
	}
	if e.Link != "" {
		event["links"] = []any{map[string]string{"href": e.Link, "text": m.LinkLabel}}
	}
	return s.postJSON(ctx, endpoint, event, nil)
}

// truncate cuts s to at most n characters.
func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
