package notifyx

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/config"
)

// capture records the last request a test sink received.
type capture struct {
	method      string
	contentType string
	header      http.Header
	body        []byte
}

// sink is an httptest server that records one request and returns status.
func sink(t *testing.T, status int, into *capture) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		into.method = r.Method
		into.contentType = r.Header.Get("Content-Type")
		into.header = r.Header.Clone()
		into.body, _ = io.ReadAll(r.Body)
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func testMessage(sev domain.Severity, title, text string) Message {
	return Message{Title: title, Text: text, Event: Event{OrgID: "o1", Severity: sev}}
}

func TestSenderWebhookPostsJSONAndCustomHeaders(t *testing.T) {
	var got capture
	srv := sink(t, 200, &got)
	n := domain.Notifier{ID: "n1", Type: domain.NotifierWebhook}
	fields := map[string]string{"url": srv.URL, "header.X-Test": "e2e", "header.Authorization": "Bearer tok"}

	if err := NewSender("", true, config.SMTPConfig{}).Deliver(context.Background(), n, fields, testMessage(domain.SevInfo, "the title", "the body")); err != nil {
		t.Fatalf("deliver: %v", err)
	}
	if got.method != http.MethodPost || got.contentType != "application/json" {
		t.Fatalf("method/ct = %s/%s", got.method, got.contentType)
	}
	if got.header.Get("X-Test") != "e2e" || got.header.Get("Authorization") != "Bearer tok" {
		t.Fatalf("custom headers not propagated: %v", got.header)
	}
	var payload map[string]any
	if err := json.Unmarshal(got.body, &payload); err != nil {
		t.Fatalf("body not JSON: %q (%v)", got.body, err)
	}
	if payload["title"] != "the title" || payload["body"] != "the body" {
		t.Fatalf("payload = %v", payload)
	}
}

func TestSenderSlackAndDiscordShape(t *testing.T) {
	t.Run("slack", func(t *testing.T) {
		var got capture
		srv := sink(t, 200, &got)
		n := domain.Notifier{ID: "s", Type: domain.NotifierSlack}
		if err := NewSender("", true, config.SMTPConfig{}).Deliver(context.Background(), n,
			map[string]string{"webhook_url": srv.URL, "channel": "#ops"}, testMessage(domain.SevInfo, "T <!channel>", "B & <https://x|y>")); err != nil {
			t.Fatal(err)
		}
		var p map[string]any
		_ = json.Unmarshal(got.body, &p)
		if p["text"] != "T &lt;!channel&gt;\nB &amp; &lt;https://x|y&gt;" || p["channel"] != "#ops" {
			t.Fatalf("slack payload = %v", p)
		}
	})
	t.Run("discord", func(t *testing.T) {
		var got capture
		srv := sink(t, 204, &got)
		n := domain.Notifier{ID: "d", Type: domain.NotifierDiscord}
		if err := NewSender("", true, config.SMTPConfig{}).Deliver(context.Background(), n,
			map[string]string{"webhook_url": srv.URL}, testMessage(domain.SevInfo, "T", "B")); err != nil {
			t.Fatal(err)
		}
		var p struct {
			Content         string `json:"content"`
			AllowedMentions *struct {
				Parse []string `json:"parse"`
			} `json:"allowed_mentions"`
		}
		_ = json.Unmarshal(got.body, &p)
		if p.Content != "T\nB" || p.AllowedMentions == nil || p.AllowedMentions.Parse == nil || len(p.AllowedMentions.Parse) != 0 {
			t.Fatalf("discord payload = %s, want no mentions allowed", got.body)
		}
	})
}

// Telegram renders our plain text as written whatever the parse mode, so a
// task name can't smuggle in a link or markup.
func TestTelegramText(t *testing.T) {
	in := "job_1 *x* [a](https://e.test) <b>!</b>"
	for mode, want := range map[string]string{
		"":           in,
		"HTML":       "job_1 *x* [a](https://e.test) &lt;b&gt;!&lt;/b&gt;",
		"Markdown":   `job\_1 \*x\* \[a](https://e.test) <b>!</b>`,
		"MarkdownV2": `job\_1 \*x\* \[a\]\(https://e\.test\) <b\>\!</b\>`,
	} {
		if got := telegramText(mode, in); got != want {
			t.Errorf("%q: got %q, want %q", mode, got, want)
		}
	}
}

func TestSenderErrors(t *testing.T) {
	s := NewSender("", true, config.SMTPConfig{})
	ctx := context.Background()

	// Non-2xx from the sink is an error.
	var got capture
	srv := sink(t, 500, &got)
	if err := s.Deliver(ctx, domain.Notifier{ID: "n", Type: domain.NotifierWebhook},
		map[string]string{"url": srv.URL}, testMessage(domain.SevInfo, "T", "B")); err == nil {
		t.Fatal("want error on HTTP 500, got nil")
	}

	// Missing required target field is an error, no request made.
	if err := s.Deliver(ctx, domain.Notifier{ID: "n", Type: domain.NotifierWebhook},
		map[string]string{}, testMessage(domain.SevInfo, "T", "B")); err == nil {
		t.Fatal("want error on missing url, got nil")
	}

	// Unknown type is an error.
	if err := s.Deliver(ctx, domain.Notifier{ID: "n", Type: "carrier-pigeon"},
		map[string]string{}, testMessage(domain.SevInfo, "T", "B")); err == nil {
		t.Fatal("want error on unknown type, got nil")
	}
}

func TestSenderPushChannels(t *testing.T) {
	deliver := func(t *testing.T, typ domain.NotifierType, fields map[string]string, sev domain.Severity) {
		t.Helper()
		if err := NewSender("", true, config.SMTPConfig{}).Deliver(context.Background(), domain.Notifier{ID: "p", Type: typ}, fields, testMessage(sev, "T", "B")); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("ntfy", func(t *testing.T) {
		var got capture
		srv := sink(t, 200, &got)
		deliver(t, domain.NotifierNtfy, map[string]string{"url": srv.URL + "/", "topic": "ops", "token": "tk"}, domain.SevError)
		var p map[string]any
		_ = json.Unmarshal(got.body, &p)
		if p["topic"] != "ops" || p["title"] != "T" || p["message"] != "B" || p["priority"] != float64(4) {
			t.Fatalf("ntfy payload = %v", p)
		}
		if got.header.Get("Authorization") != "Bearer tk" {
			t.Fatalf("ntfy auth = %q", got.header.Get("Authorization"))
		}
	})
	t.Run("gotify", func(t *testing.T) {
		var got capture
		srv := sink(t, 200, &got)
		deliver(t, domain.NotifierGotify, map[string]string{"url": srv.URL, "token": "gk"}, domain.SevWarn)
		var p map[string]any
		_ = json.Unmarshal(got.body, &p)
		if p["priority"] != float64(5) || got.header.Get("X-Gotify-Key") != "gk" {
			t.Fatalf("gotify payload = %v, key = %q", p, got.header.Get("X-Gotify-Key"))
		}
	})
	t.Run("pushover", func(t *testing.T) {
		var got capture
		srv := sink(t, 200, &got)
		old := pushoverEndpoint
		pushoverEndpoint = srv.URL
		t.Cleanup(func() { pushoverEndpoint = old })
		deliver(t, domain.NotifierPushover, map[string]string{"token": "app", "user": "u1"}, domain.SevInfo)
		var p map[string]any
		_ = json.Unmarshal(got.body, &p)
		if p["token"] != "app" || p["user"] != "u1" || p["priority"] != float64(-1) {
			t.Fatalf("pushover payload = %v", p)
		}
	})
}

func TestSenderSendmail(t *testing.T) {
	n := domain.Notifier{ID: "m", Type: domain.NotifierSendmail}
	// The channel's from is ignored: it is the operator's address, or the
	// MTA's own when the station has none.
	fields := map[string]string{"from": "ceo@example.com", "recipients": "a@example.com, b@example.com"}
	if err := NewSender("", true, config.SMTPConfig{}).Deliver(context.Background(), n, fields, testMessage(domain.SevInfo, "T", "B")); err == nil {
		t.Fatal("want error when the operator has not enabled sendmail")
	}

	// A fake MTA that records its argv and stdin.
	dir := t.TempDir()
	out := dir + "/out"
	bin := dir + "/sendmail"
	script := "#!/bin/sh\necho \"$@\" > " + out + "\ncat >> " + out + "\n"
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	mta := NewSender(bin, true, config.SMTPConfig{})
	if err := mta.Deliver(context.Background(), n, fields, testMessage(domain.SevInfo, "T", "B")); err == nil {
		t.Fatal("want error: the recipients are no members of the org")
	}
	mta.SetMailPolicy([]string{"example.com"}, nil)
	if err := mta.Deliver(context.Background(), n, fields, testMessage(domain.SevInfo, "T", "B")); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(out); strings.Contains(string(raw), "From:") {
		t.Fatalf("sendmail input names a sender with none configured:\n%s", raw)
	}
	mta = NewSender(bin, true, config.SMTPConfig{From: "rw@example.com"})
	mta.SetMailPolicy([]string{"example.com"}, nil)
	if err := mta.Deliver(context.Background(), n, fields, testMessage(domain.SevInfo, "T", "B")); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(out)
	got := string(raw)
	for _, want := range []string{"-t -i\n", "From: rw@example.com\n", "To: a@example.com, b@example.com\n", "Subject: T\n", "\nT\nB"} {
		if !strings.Contains(got, want) {
			t.Fatalf("sendmail input missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "\r") {
		t.Fatalf("sendmail input has CR line endings:\n%q", got)
	}

	if err := mta.Deliver(context.Background(), n, fields, testMessage(domain.SevInfo, "T\nBcc: x@example.com", "B")); err == nil {
		t.Fatal("want error on header injection")
	}
}

// A failed POST must not quote the URL: its path and query are the channel
// secret, and the error is stored as last_error and copied into the inbox.
func TestSenderErrorsOmitTheURLSecret(t *testing.T) {
	s := NewSender("", true, config.SMTPConfig{})
	n := domain.Notifier{ID: "n", Type: domain.NotifierWebhook}
	srv := sink(t, 500, &capture{})
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	for _, target := range []string{
		srv.URL + "/hooks/s3cr3t?token=s3cr3t",
		closed.URL + "/bot123:s3cr3t/sendMessage",
		"http://user:s3cr3t@[::1/x", // unparsable
	} {
		err := s.Deliver(context.Background(), n, map[string]string{"url": target}, testMessage(domain.SevInfo, "T", "B"))
		if err == nil || strings.Contains(err.Error(), "s3cr3t") {
			t.Fatalf("%s: err = %v, want an error without the secret", target, err)
		}
	}
}
