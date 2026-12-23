package notifyx

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/config"
)

const testSigningSecret = "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw"

func failedRun() Message {
	exit := 1
	return Message{
		Title: "web-01/[x](http://evil.test) failed", Text: "Exit code 1\nTue 14 Nov 2023", LinkLabel: "View run",
		Event: Event{
			ID: "run1", Kind: "run.failed", Severity: domain.SevError, OccurredAt: time.Unix(1700000000, 0).UTC(), Count: 1,
			OrgID: "o1", RunnerID: "web-01", TaskID: "t1", TaskName: "backup", RunID: "run1", ExitCode: &exit,
			Link: "https://station.test/tasks/t1/runs/run1",
		},
		Incident: "o1/run.failed/t1",
	}
}

func deliverTo(t *testing.T, typ domain.NotifierType, fields map[string]string, m Message) {
	t.Helper()
	if err := NewSender("", true, config.SMTPConfig{}).Deliver(t.Context(), domain.Notifier{ID: "n", Type: typ}, fields, m); err != nil {
		t.Fatal(err)
	}
}

// title and body stay what they were before the structured fields came.
func TestWebhookPayload(t *testing.T) {
	var got capture
	srv := sink(t, 200, &got)
	deliverTo(t, domain.NotifierWebhook, map[string]string{"url": srv.URL}, failedRun())
	want := `{"title":"web-01/[x](http://evil.test) failed",` +
		`"body":"Exit code 1\nTue 14 Nov 2023\nView run: https://station.test/tasks/t1/runs/run1",` +
		`"id":"run1","kind":"run.failed","severity":"error","occurredAt":"2023-11-14T22:13:20Z","count":1,` +
		`"orgId":"o1","runnerId":"web-01","taskId":"t1","taskName":"backup","runId":"run1","exitCode":1,` +
		`"link":"https://station.test/tasks/t1/runs/run1"}`
	if string(got.body) != want {
		t.Fatalf("payload:\n%s\nwant:\n%s", got.body, want)
	}
	if got.header.Get("webhook-signature") != "" {
		t.Fatal("signed without a secret")
	}
}

func TestWebhookSignature(t *testing.T) {
	// The example of the Standard Webhooks libraries.
	h := http.Header{}
	err := sign(h, testSigningSecret, "msg_p5jXN8AQM9LWM0D4loKWxJek", time.Unix(1614265330, 0), []byte(`{"test": 2432232314}`))
	if want := "v1,g0hM9SsE+OTPJTGt/tmIKtSyZlE3uFJELVlNIOLJ1OE="; err != nil || h.Get("webhook-signature") != want {
		t.Fatalf("signature = %q (%v), want %q", h.Get("webhook-signature"), err, want)
	}

	var got capture
	srv := sink(t, 200, &got)
	deliverTo(t, domain.NotifierWebhook, map[string]string{
		"url": srv.URL, "signing_secret": testSigningSecret, "header.Webhook-Signature": "v1,forged",
	}, failedRun())
	ts := got.header.Get("webhook-timestamp")
	secs, err := strconv.ParseInt(ts, 10, 64)
	if err != nil || time.Since(time.Unix(secs, 0)) > time.Minute {
		t.Fatalf("webhook-timestamp = %q, want now", ts)
	}
	check := http.Header{}
	if err := sign(check, testSigningSecret, "run1", time.Unix(secs, 0), got.body); err != nil {
		t.Fatal(err)
	}
	if s := got.header.Get("webhook-signature"); s != check.Get("webhook-signature") || got.header.Get("webhook-id") != "run1" {
		t.Fatalf("headers = %v, want the signature %q", got.header, check.Get("webhook-signature"))
	}
}

func TestTeamsCard(t *testing.T) {
	var got capture
	srv := sink(t, 202, &got)
	deliverTo(t, domain.NotifierTeams, map[string]string{"webhook_url": srv.URL}, failedRun())
	var p struct {
		Type        string
		Attachments []struct {
			ContentType string
			Content     struct {
				Type, Version string
				Body          []struct {
					Type    string
					Inlines []struct{ Type, Text, Color string }
				}
				Actions []struct{ Type, Title, URL string }
			}
		}
	}
	if err := json.Unmarshal(got.body, &p); err != nil {
		t.Fatal(err)
	}
	if p.Type != "message" || len(p.Attachments) != 1 || p.Attachments[0].ContentType != "application/vnd.microsoft.card.adaptive" {
		t.Fatalf("payload = %s", got.body)
	}
	card := p.Attachments[0].Content
	var lines []string
	for _, b := range card.Body {
		// A TextBlock would render the task name's Markdown link.
		if b.Type != "RichTextBlock" || len(b.Inlines) != 1 || b.Inlines[0].Type != "TextRun" {
			t.Fatalf("body = %s", got.body)
		}
		lines = append(lines, b.Inlines[0].Text)
	}
	if s := strings.Join(lines, "|"); s != "web-01/[x](http://evil.test) failed|Exit code 1|Tue 14 Nov 2023" {
		t.Fatalf("lines = %q", s)
	}
	if card.Type != "AdaptiveCard" || card.Version != "1.2" || card.Body[0].Inlines[0].Color != "attention" {
		t.Fatalf("card = %s", got.body)
	}
	if len(card.Actions) != 1 || card.Actions[0].Type != "Action.OpenUrl" || card.Actions[0].URL != "https://station.test/tasks/t1/runs/run1" {
		t.Fatalf("actions = %+v", card.Actions)
	}
}

func TestPagerDutyEvents(t *testing.T) {
	var us, eu capture
	old := pagerDutyEndpoints
	pagerDutyEndpoints = map[string]string{"us": sink(t, 202, &us).URL, "eu": sink(t, 202, &eu).URL}
	t.Cleanup(func() { pagerDutyEndpoints = old })

	m := failedRun()
	m.Title = strings.Repeat("ž", 2000)
	deliverTo(t, domain.NotifierPagerDuty, map[string]string{"routing_key": "k"}, m)
	var p struct {
		RoutingKey  string `json:"routing_key"`
		EventAction string `json:"event_action"`
		DedupKey    string `json:"dedup_key"`
		Payload     struct {
			Summary, Source, Severity, Timestamp, Component, Class string
			CustomDetails                                          map[string]any `json:"custom_details"`
		}
		Links []struct{ Href, Text string }
	}
	if err := json.Unmarshal(us.body, &p); err != nil {
		t.Fatal(err)
	}
	if p.RoutingKey != "k" || p.EventAction != "trigger" || p.DedupKey != "o1/run.failed/t1" {
		t.Fatalf("event = %s", us.body)
	}
	if n := len([]rune(p.Payload.Summary)); n != maxPagerDutySummary {
		t.Fatalf("summary is %d characters", n)
	}
	if p.Payload.Source != "web-01" || p.Payload.Severity != "error" || p.Payload.Component != "backup" ||
		p.Payload.Class != "run.failed" || p.Payload.Timestamp != "2023-11-14T22:13:20Z" || p.Payload.CustomDetails["exitCode"] != float64(1) {
		t.Fatalf("payload = %s", us.body)
	}
	if len(p.Links) != 1 || p.Links[0].Href != m.Event.Link {
		t.Fatalf("links = %+v", p.Links)
	}

	m.Resolved = true
	deliverTo(t, domain.NotifierPagerDuty, map[string]string{"routing_key": "k", "region": "eu"}, m)
	if want := `{"dedup_key":"o1/run.failed/t1","event_action":"resolve","routing_key":"k"}`; string(eu.body) != want {
		t.Fatalf("resolve = %s, want %s", eu.body, want)
	}
}
