// Package notifyx is the outbound notification-channel transport: the HTTP and
// SMTP side of delivering a rendered notification to Slack, Discord, a generic
// webhook, Telegram, ntfy, Gotify, Pushover, or email (SMTP or local sendmail). It is deliberately separate from the scheduler's
// notifydelivery business package, which must not import HTTP transport
// (depguard scheduler-no-transport). notifydelivery owns routing, coalescing,
// and rendering; it calls Sender.Deliver with already-merged config∪secret
// fields and the rendered title/body.
package notifyx

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/config"
)

// httpTimeout bounds an outbound channel POST (slack/discord/webhook/telegram).
const httpTimeout = 15 * time.Second

// Sender performs the channel side effect for a rendered notification.
type Sender struct {
	http *http.Client
	// sendmailPath is the operator-configured MTA binary; empty disables the
	// sendmail channel (see NewSender).
	sendmailPath string
	// dialer guards the SMTP channel's connections the same way http does.
	dialer *net.Dialer
	// relay is the instance's own SMTP relay (RUNWISP_SMTP_*), used by email
	// channels that name no server of their own. Host empty: none.
	relay config.SMTPConfig
	// mailDomains and member gate the relay and sendmail recipients (see
	// SetMailPolicy).
	mailDomains []string
	member      MemberEmail
}

// NewSender builds a Sender with a bounded HTTP client. sendmailPath is the
// operator's opt-in for the sendmail channel (RUNWISP_NOTIFY_SENDMAIL_PATH):
// that channel runs a binary on the Station host, so an org admin can only use
// it once the operator has named one. Empty disables it. Unless allowPrivate
// (RUNWISP_NOTIFY_ALLOW_PRIVATE) is set, channels may only reach public
// addresses, so an org admin can't aim a webhook at the database or instance metadata.
// relay is the operator's SMTP relay, the fallback for email channels without
// a host (zero value: none).
func NewSender(sendmailPath string, allowPrivate bool, relay config.SMTPConfig) *Sender {
	return &Sender{http: newHTTPClient(allowPrivate), sendmailPath: sendmailPath, dialer: newDialer(allowPrivate), relay: relay}
}

// Deliver dispatches the rendered message on the notifier's channel. fields is
// the notifier's config merged with its opened secrets; sev sets the push
// priority on channels that have one. Errors are returned for the caller to log.
func (s *Sender) Deliver(ctx context.Context, orgID string, n domain.Notifier, fields map[string]string, sev domain.Severity, title, body string) error {
	switch n.Type {
	case domain.NotifierSlack:
		return s.deliverSlack(ctx, n, fields, title, body)
	case domain.NotifierDiscord:
		return s.deliverDiscord(ctx, n, fields, title, body)
	case domain.NotifierWebhook:
		return s.deliverWebhook(ctx, n, fields, title, body)
	case domain.NotifierTelegram:
		return s.deliverTelegram(ctx, n, fields, title, body)
	case domain.NotifierNtfy:
		return s.deliverNtfy(ctx, n, fields, sev, title, body)
	case domain.NotifierGotify:
		return s.deliverGotify(ctx, n, fields, sev, title, body)
	case domain.NotifierPushover:
		return s.deliverPushover(ctx, n, fields, sev, title, body)
	case domain.NotifierSMTP:
		return s.deliverSMTP(ctx, orgID, n, fields, title, body)
	case domain.NotifierSendmail:
		return s.deliverSendmail(ctx, orgID, n, fields, title, body)
	default:
		return fmt.Errorf("notifyx: unsupported channel type %q", n.Type)
	}
}

func (s *Sender) deliverSlack(ctx context.Context, n domain.Notifier, fields map[string]string, title, body string) error {
	hook := fields["webhook_url"]
	if hook == "" {
		return fmt.Errorf("slack %s: missing webhook_url", n.ID)
	}
	payload := map[string]string{"text": slackEscape.Replace(joinTitleBody(title, body))}
	if ch := fields["channel"]; ch != "" {
		payload["channel"] = ch
	}
	return s.postJSON(ctx, hook, payload, nil)
}

func (s *Sender) deliverDiscord(ctx context.Context, n domain.Notifier, fields map[string]string, title, body string) error {
	hook := fields["webhook_url"]
	if hook == "" {
		return fmt.Errorf("discord %s: missing webhook_url", n.ID)
	}
	return s.postJSON(ctx, hook, map[string]any{
		"content": joinTitleBody(title, body),
		// The text is ours, with task names and messages a daemon reports:
		// none of it may ping @everyone, a role or a user.
		"allowed_mentions": map[string]any{"parse": []string{}},
	}, nil)
}

// slackEscape escapes the characters Slack reads as control sequences, so a
// task name like "<!channel>" or "<https://x|y>" is shown, not acted on.
var slackEscape = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

// telegramText escapes text for parse_mode, so the plain text we send renders
// as written and a daemon-reported name can't inject links or markup.
func telegramText(parseMode, text string) string {
	switch parseMode {
	case "HTML":
		return html.EscapeString(text)
	case "MarkdownV2":
		return markdownV2Escape.Replace(text)
	case "Markdown":
		return markdownEscape.Replace(text)
	}
	return text
}

var (
	markdownV2Escape = strings.NewReplacer(`\`, `\\`, "_", `\_`, "*", `\*`, "[", `\[`, "]", `\]`, "(", `\(`, ")", `\)`,
		"~", `\~`, "`", "\\`", ">", `\>`, "#", `\#`, "+", `\+`, "-", `\-`, "=", `\=`, "|", `\|`, "{", `\{`, "}", `\}`,
		".", `\.`, "!", `\!`)
	markdownEscape = strings.NewReplacer("_", `\_`, "*", `\*`, "`", "\\`", "[", `\[`)
)

func (s *Sender) deliverWebhook(ctx context.Context, n domain.Notifier, fields map[string]string, title, body string) error {
	target := fields["url"]
	if target == "" {
		return fmt.Errorf("webhook %s: missing url", n.ID)
	}
	// Custom headers ride under "header.<Name>" keys, sealed with the secrets
	// (older rows may still hold them in config).
	var headers http.Header
	for k, v := range fields {
		if name, ok := strings.CutPrefix(k, "header."); ok && name != "" {
			if headers == nil {
				headers = http.Header{}
			}
			headers.Set(name, v)
		}
	}
	return s.postJSON(ctx, target, map[string]any{"title": title, "body": body}, headers)
}

