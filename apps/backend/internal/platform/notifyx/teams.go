package notifyx

import (
	"context"
	"fmt"
	"strings"

	"github.com/runwisp/station-backend/internal/domain"
)

// teamsColor maps severity onto Adaptive Card text colors.
var teamsColor = map[domain.Severity]string{domain.SevError: "attention", domain.SevWarn: "warning"}

// deliverTeams posts an Adaptive Card to a Teams workflow's webhook trigger
// ("When a Teams webhook request is received"), which replaced the retired
// Office 365 connectors.
func (s *Sender) deliverTeams(ctx context.Context, n domain.Notifier, fields map[string]string, m Message) error {
	hook := fields["webhook_url"]
	if hook == "" {
		return fmt.Errorf("teams %s: missing webhook_url", n.ID)
	}
	color := teamsColor[m.Event.Severity]
	if color == "" {
		color = "default"
	}
	body := []any{teamsText(map[string]any{"text": m.Title, "weight": "bolder", "size": "medium", "color": color})}
	for line := range strings.Lines(m.Text) {
		body = append(body, teamsText(map[string]any{"text": strings.TrimSuffix(line, "\n")}))
	}
	card := map[string]any{
		"$schema": "http://adaptivecards.io/schemas/adaptive-card.json",
		"type":    "AdaptiveCard",
		"version": "1.2",
		"body":    body,
	}
	if m.Event.Link != "" {
		card["actions"] = []any{map[string]any{"type": "Action.OpenUrl", "title": m.LinkLabel, "url": m.Event.Link}}
	}
	return s.postJSON(ctx, hook, map[string]any{
		"type": "message",
		"attachments": []any{map[string]any{
			"contentType": "application/vnd.microsoft.card.adaptive",
			"contentUrl":  nil,
			"content":     card,
		}},
	}, nil)
}

// teamsText is one line of a card. A RichTextBlock, because a TextBlock reads
// Markdown: a daemon-reported task name could put a link in it.
func teamsText(run map[string]any) map[string]any {
	run["type"] = "TextRun"
	return map[string]any{"type": "RichTextBlock", "spacing": "small", "inlines": []any{run}}
}
