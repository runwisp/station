package notifyx

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"

	"github.com/runwisp/station-backend/internal/domain"
)

// maxSendmailStderr caps how much of the MTA's complaint is carried into the
// error, which ends up in a log line and a delivery-failed inbox row.
const maxSendmailStderr = 4 << 10

// deliverSendmail pipes the notification as a plain-text email into the
// Station host's MTA, the way crond delivers MAILTO. config fields:
// recipients (comma/space separated). The binary is the operator's
// RUNWISP_NOTIFY_SENDMAIL_PATH, never a notifier field: an org admin must not
// be able to pick what the Station executes. Nor the sender: the mail is from
// RUNWISP_SMTP_FROM, or with that unset whoever the MTA puts in (the user
// Station runs as). A channel's own from would let any org admin send as
// anyone@the-operator's-domain through the operator's MTA. A from left in
// an older channel's config is ignored.
func (s *Sender) deliverSendmail(ctx context.Context, orgID string, n domain.Notifier, fields map[string]string, m Message) error {
	if s.sendmailPath == "" {
		return fmt.Errorf("sendmail %s: disabled on this Station (the operator enables it with RUNWISP_NOTIFY_SENDMAIL_PATH)", n.ID)
	}
	from := s.relay.From
	recipients := splitAddrList(fields["recipients"])
	if len(recipients) == 0 {
		return fmt.Errorf("sendmail %s: recipients are required", n.ID)
	}
	subject := strings.TrimSpace(m.Title)
	if subject == "" {
		subject = "Runwisp notification"
	}
	if err := rejectHeaderCRLF(subject, from, recipients); err != nil {
		return fmt.Errorf("sendmail %s: %w", n.ID, err)
	}
	recipients, err := s.operatorRecipients(ctx, orgID, n.ID, recipients, m.Test)
	if err != nil {
		return fmt.Errorf("sendmail %s: %w", n.ID, err)
	}
	// sendmail reads a local message with bare LF line endings.
	msg := bytes.ReplaceAll(buildEmail(from, recipients, subject, joinTitleBody(m.Title, m.Body()), ""), []byte("\r\n"), []byte("\n"))

	// -t takes the recipients from the headers, so no address ever reaches the
	// command line. -i stops a lone "." body line from ending the message early.
	cmd := exec.CommandContext(ctx, s.sendmailPath, "-t", "-i")
	cmd.Stdin = bytes.NewReader(msg)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		out := strings.TrimSpace(stderr.String())
		if len(out) > maxSendmailStderr {
			out = out[:maxSendmailStderr] + "…"
		}
		if out != "" {
			return fmt.Errorf("sendmail %s: %w: %s", n.ID, err, out)
		}
		return fmt.Errorf("sendmail %s: %w", n.ID, err)
	}
	return nil
}
