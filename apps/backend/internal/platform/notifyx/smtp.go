package notifyx

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/smtp"
	"net/textproto"
	"strconv"
	"strings"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
)

// smtpDialTimeout bounds the relay dial + handshake. SMTP has no context hook,
// so the deadline is enforced via the net.Dialer + connection deadline. A var
// so tests can shorten it.
var smtpDialTimeout = 20 * time.Second

// deliverSMTP renders the event as a plain-text email and sends it via a
// transient connection. config fields: host, port, from, recipients (comma/
// space separated), tls (starttls|implicit|none), username; secret: password.
// A channel with no host sends through the instance relay (RUNWISP_SMTP_*)
// instead, with the relay's own port, TLS, credentials and from address.
func (s *Sender) deliverSMTP(ctx context.Context, orgID string, n domain.Notifier, fields map[string]string, title, body string) error {
	host := strings.TrimSpace(fields["host"])
	from := strings.TrimSpace(fields["from"])
	recipients := splitAddrList(fields["recipients"])
	if len(recipients) == 0 {
		return fmt.Errorf("smtp %s: recipients are required", n.ID)
	}
	subject := strings.TrimSpace(title)
	if subject == "" {
		subject = "Runwisp notification"
	}
	text := joinTitleBody(title, body)

	if host == "" {
		if !s.relay.Enabled() {
			return fmt.Errorf("smtp %s: no SMTP host on the channel, and the station has none configured (RUNWISP_SMTP_HOST)", n.ID)
		}
		// The operator's relay dials freely, like the station's own mail
		// (SendMail): it is not an address an org admin chose. Its from
		// address is the operator's too: a channel's own would let any org
		// admin send mail as anyone@the-operator's-domain through it, passing
		// the domain's SPF and DKIM.
		if err := s.checkOperatorRecipients(ctx, orgID, recipients); err != nil {
			return fmt.Errorf("smtp %s: %w", n.ID, err)
		}
		r := s.relay
		if err := SendMail(r.Host, r.Port, r.TLS, r.Username, r.Password, r.From, recipients, subject, text, ""); err != nil {
			return fmt.Errorf("smtp %s: %w", n.ID, err)
		}
		return nil
	}

	if from == "" {
		return fmt.Errorf("smtp %s: from is required with a host", n.ID)
	}
	port := 587
	if p := strings.TrimSpace(fields["port"]); p != "" {
		if v, err := strconv.Atoi(p); err == nil && v > 0 {
			port = v
		}
	}
	d := *s.dialer
	d.Timeout = smtpDialTimeout
	err := sendMailVia(&d, host, port, fields["tls"], fields["username"], fields["password"], from, recipients, subject, text, "")
	if err != nil {
		return fmt.Errorf("smtp %s: %w", n.ID, err)
	}
	return nil
}

// SendMail renders an email and sends it through the relay at host:port,
// giving up after smtpDialTimeout. tlsMode is starttls|implicit|none ("" derives
// it from the port); an empty username skips AUTH. A non-empty html is sent as
// the rich alternative to the plain-text body.
func SendMail(host string, port int, tlsMode, username, password, from string, to []string, subject, body, html string) error {
	return sendMailVia(&net.Dialer{Timeout: smtpDialTimeout}, host, port, tlsMode, username, password, from, to, subject, body, html)
}

// sendMailVia is SendMail over a caller-supplied dialer: the operator's relay
// dials freely, notifier channels dial through the public-only guard.
func sendMailVia(dialer *net.Dialer, host string, port int, tlsMode, username, password, from string, to []string, subject, body, html string) error {
	if err := rejectHeaderCRLF(subject, from, to); err != nil {
		return err
	}
	var auth smtp.Auth
	if username != "" {
		auth = smtp.PlainAuth("", username, password, host)
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	return sendMail(dialer, addr, host, normalizeTLSMode(tlsMode, port), auth, from, to, buildEmail(from, to, subject, body, html))
}

// sendMail dials the relay (honoring the TLS mode), authenticates if asked, and
// writes the message. A fresh connection per send keeps TLS-mode handling
// simple; notification volume is tiny.
func sendMail(dialer *net.Dialer, addr, serverName, tlsMode string, auth smtp.Auth, from string, to []string, msg []byte) error {
	var conn net.Conn
	var err error
	if tlsMode == "implicit" {
		conn, err = tls.DialWithDialer(dialer, "tcp", addr, &tls.Config{ServerName: serverName, MinVersion: tls.VersionTLS12})
	} else {
		conn, err = dialer.Dial("tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("smtp dial: %w", err)
	}
	_ = conn.SetDeadline(time.Now().Add(smtpDialTimeout))

