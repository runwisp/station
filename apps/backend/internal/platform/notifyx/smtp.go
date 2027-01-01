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
	"net/mail"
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
func (s *Sender) deliverSMTP(ctx context.Context, orgID string, n domain.Notifier, fields map[string]string, m Message) error {
	host := strings.TrimSpace(fields["host"])
	from := strings.TrimSpace(fields["from"])
	recipients := splitAddrList(fields["recipients"])
	if len(recipients) == 0 {
		return fmt.Errorf("smtp %s: recipients are required", n.ID)
	}
	subject := strings.TrimSpace(m.Title)
	if subject == "" {
		subject = "Runwisp notification"
	}
	text := joinTitleBody(m.Title, m.Body())

	if host == "" {
		if !s.relay.Enabled() {
			return fmt.Errorf("smtp %s: no SMTP host on the channel, and the station has none configured (RUNWISP_SMTP_HOST)", n.ID)
		}
		// The operator's relay dials freely, like the station's own mail
		// (SendMail): it is not an address an org admin chose. Its from
		// address is the operator's too: a channel's own would let any org
		// admin send mail as anyone@the-operator's-domain through it, passing
		// the domain's SPF and DKIM.
		recipients, err := s.operatorRecipients(ctx, orgID, n.ID, recipients, m.Test)
		if err != nil {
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
	// The envelope takes the bare address, the header keeps the name.
	sender := from
	if a, err := mail.ParseAddress(from); err == nil {
		sender = a.Address
	}
	var auth smtp.Auth
	if username != "" {
		auth = smtp.PlainAuth("", username, password, host)
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	return sendMail(dialer, addr, host, normalizeTLSMode(tlsMode, port), auth, sender, to, buildEmail(from, to, subject, body, html))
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

	client, err := smtp.NewClient(conn, serverName)
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("smtp client: %w", err)
	}
	defer func() { _ = client.Close() }()

	if tlsMode == "starttls" {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			// Do not silently downgrade: a relay that stops offering STARTTLS
			// (a misconfiguration or an active attacker) must fail the send,
			// not hand the message and any reset link over in plaintext. A
			// loopback relay is exempt because there is no network to tap;
			// anything else opts in with tls=none.
			if !loopbackRelay(serverName) {
				return errors.New("smtp starttls: relay does not offer STARTTLS")
			}
		} else if err := client.StartTLS(&tls.Config{ServerName: serverName, MinVersion: tls.VersionTLS12}); err != nil {
			return fmt.Errorf("smtp starttls: %w", err)
		}
	}
	if auth != nil {
		if err := client.Auth(auth); err != nil {
			return fmt.Errorf("smtp auth: %w", err)
		}
	}
	if err := client.Mail(from); err != nil {
		return fmt.Errorf("smtp mail: %w", err)
	}
	for _, rcpt := range to {
		if err := client.Rcpt(rcpt); err != nil {
			return fmt.Errorf("smtp rcpt %q: %w", rcpt, err)
		}
	}
	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("smtp data: %w", err)
	}
	if _, err := w.Write(msg); err != nil {
		return fmt.Errorf("smtp write: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("smtp close: %w", err)
	}
	return client.Quit()
}

// loopbackRelay reports a relay reached over the loopback interface, where
// opportunistic plaintext cannot be observed by a network attacker. Everything
// else must offer STARTTLS or be configured with tls=none.
func loopbackRelay(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// rejectHeaderCRLF guards the header-bound values: any CR/LF could inject
// headers (or, for sendmail -t, recipients).
func rejectHeaderCRLF(subject, from string, to []string) error {
	for _, v := range append([]string{subject, from}, to...) {
		if strings.ContainsAny(v, "\r\n") {
			return fmt.Errorf("header value contains CR/LF")
		}
	}
	return nil
}

// buildEmail assembles a minimal RFC 5322 message: plain text, or
// multipart/alternative when html is set. The subject is RFC 2047-encoded: a
// no-op for ASCII, and readable rather than mojibake for a task name that isn't.
func buildEmail(from string, to []string, subject, body, html string) []byte {
	var b bytes.Buffer
	if from != "" { // sendmail fills in its own sender
		if a, err := mail.ParseAddress(from); err == nil && a.Name != "" {
			from = a.String() // quotes or encodes the name as needed
		}
		fmt.Fprintf(&b, "From: %s\r\n", from)
	}
	fmt.Fprintf(&b, "To: %s\r\n", strings.Join(to, ", "))
	fmt.Fprintf(&b, "Subject: %s\r\n", mime.QEncoding.Encode("utf-8", subject))
	fmt.Fprintf(&b, "Date: %s\r\n", time.Now().Format(time.RFC1123Z))
	b.WriteString("MIME-Version: 1.0\r\n")
	b.WriteString("Auto-Submitted: auto-generated\r\n")
	if html == "" {
		b.WriteString("Content-Type: text/plain; charset=UTF-8\r\n\r\n")
		b.WriteString(strings.ReplaceAll(body, "\n", "\r\n"))
		return b.Bytes()
	}
	mw := multipart.NewWriter(&b)
	fmt.Fprintf(&b, "Content-Type: multipart/alternative; boundary=%s\r\n\r\n", mw.Boundary())
	// Text first: clients render the last alternative they understand.
	for _, p := range []struct{ ctype, content string }{{"text/plain", body}, {"text/html", html}} {
		w, _ := mw.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {p.ctype + "; charset=UTF-8"},
			"Content-Transfer-Encoding": {"quoted-printable"},
		})
		qp := quotedprintable.NewWriter(w)
		_, _ = qp.Write([]byte(p.content)) // text mode: LF becomes CRLF
		_ = qp.Close()
	}
	_ = mw.Close()
	return b.Bytes()
}

// normalizeTLSMode resolves the tls knob, port-deriving the default: 465 →
// implicit, everything else → starttls.
func normalizeTLSMode(mode string, port int) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "implicit":
		return "implicit"
	case "none":
		return "none"
	case "starttls":
		return "starttls"
	}
	if port == 465 {
		return "implicit"
	}
	return "starttls"
}

// splitAddrList splits a comma/whitespace-separated recipient list.
func splitAddrList(s string) []string {
	fields := strings.FieldsFunc(s, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == ';'
	})
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}
