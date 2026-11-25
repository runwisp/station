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

func (s *Sender) deliverTelegram(ctx context.Context, n domain.Notifier, fields map[string]string, title, body string) error {
	token := fields["bot_token"]
	chatID := fields["chat_id"]
	if token == "" || chatID == "" {
		return fmt.Errorf("telegram %s: missing bot_token or chat_id", n.ID)
	}
	form := url.Values{}
	form.Set("chat_id", chatID)
	pm := fields["parse_mode"]
	form.Set("text", telegramText(pm, joinTitleBody(title, body)))
	if pm != "" {
		form.Set("parse_mode", pm)
	}
	endpoint := fmt.Sprintf("https://api.telegram.org/bot%s/sendMessage", token)
	return s.postForm(ctx, endpoint, form)
}

// ntfyDefaultURL is the public ntfy server, used when the notifier sets no url.
const ntfyDefaultURL = "https://ntfy.sh"

// pushoverEndpoint is the Pushover messages API (a var so tests can point it
// at a local sink).
var pushoverEndpoint = "https://api.pushover.net/1/messages.json"

// The push channels map severity onto their own priority scales, matching the
// daemon's default templates: ntfy 4/3/2 (high/default/low), Gotify 8/5/2, and
// Pushover 0/0/-1 (1 would bypass quiet hours; 2 needs retry/expire).
var (
	ntfyPriority     = map[domain.Severity]int{domain.SevError: 4, domain.SevWarn: 3}
	gotifyPriority   = map[domain.Severity]int{domain.SevError: 8, domain.SevWarn: 5}
	pushoverPriority = map[domain.Severity]int{domain.SevError: 0, domain.SevWarn: 0}
)

// priority looks sev up in scale, falling back to def for info/unknown.
func priority(scale map[domain.Severity]int, sev domain.Severity, def int) int {
	if p, ok := scale[sev]; ok {
		return p
	}
	return def
}

func (s *Sender) deliverNtfy(ctx context.Context, n domain.Notifier, fields map[string]string, sev domain.Severity, title, body string) error {
	topic := fields["topic"]
	if topic == "" {
		return fmt.Errorf("ntfy %s: missing topic", n.ID)
	}
	// JSON publishes go to the server root; the topic rides in the body.
	base := strings.TrimRight(cmp.Or(fields["url"], ntfyDefaultURL), "/")
	var headers http.Header
	if tok := fields["token"]; tok != "" {
		headers = http.Header{"Authorization": {"Bearer " + tok}}
	}
	return s.postJSON(ctx, base, map[string]any{
		"topic": topic, "title": title, "message": body, "priority": priority(ntfyPriority, sev, 2),
	}, headers)
}

func (s *Sender) deliverGotify(ctx context.Context, n domain.Notifier, fields map[string]string, sev domain.Severity, title, body string) error {
	base, token := fields["url"], fields["token"]
	if base == "" || token == "" {
		return fmt.Errorf("gotify %s: missing url or token", n.ID)
	}
	return s.postJSON(ctx, strings.TrimRight(base, "/")+"/message", map[string]any{
		"title": title, "message": body, "priority": priority(gotifyPriority, sev, 2),
	}, http.Header{"X-Gotify-Key": {token}})
}

func (s *Sender) deliverPushover(ctx context.Context, n domain.Notifier, fields map[string]string, sev domain.Severity, title, body string) error {
	token, user := fields["token"], fields["user"]
	if token == "" || user == "" {
		return fmt.Errorf("pushover %s: missing token or user", n.ID)
	}
	// Pushover rejects an empty message, which a bodyless event would send.
	return s.postJSON(ctx, pushoverEndpoint, map[string]any{
		"token": token, "user": user, "title": title, "message": cmp.Or(body, title),
		"priority": priority(pushoverPriority, sev, -1),
	}, nil)
}

// joinTitleBody renders the channel-agnostic message as a single text blob.
func joinTitleBody(title, body string) string {
	if body == "" {
		return title
	}
	return title + "\n" + body
}

// postJSON POSTs a JSON body and treats any 2xx as success.
func (s *Sender) postJSON(ctx context.Context, target string, payload any, headers http.Header) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(raw))
	if err != nil {
		return errBadURL
	}
	req.Header.Set("Content-Type", "application/json")
	for k, vs := range headers {
		for _, v := range vs {
			req.Header.Set(k, v)
		}
	}
	return s.do(req)
}

// postForm POSTs an application/x-www-form-urlencoded body.
func (s *Sender) postForm(ctx context.Context, target string, form url.Values) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, strings.NewReader(form.Encode()))
	if err != nil {
		return errBadURL
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return s.do(req)
}

// errBadURL replaces the parse error for a channel URL: url.Parse quotes the
// whole URL, and for Slack/Discord/webhook channels the URL is the secret.
var errBadURL = errors.New("notifyx: the channel URL is not valid")

// do sends req. Errors name only the scheme and host: the client's *url.Error
// quotes the full URL, and the path or query carries the credential (the
// Telegram bot token, the Slack/Discord webhook secret). These errors end up
// in last_error, the inbox and the logs, so they must never hold it.
func (s *Sender) do(req *http.Request) error {
	resp, err := s.http.Do(req)
	if err != nil {
		var uerr *url.Error
		if errors.As(err, &uerr) {
			err = uerr.Err
		}
		return fmt.Errorf("POST to %s://%s failed: %w", req.URL.Scheme, req.URL.Host, err)
	}
	defer func() { _ = resp.Body.Close() }()
	// Drain so the connection can be reused. The body is never echoed into
	// the error: a misbehaving endpoint could reflect the request back.
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("POST to %s://%s returned HTTP %d", req.URL.Scheme, req.URL.Host, resp.StatusCode)
	}
	return nil
}
