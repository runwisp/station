package notifyx

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/mail"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/config"
)

// A relay that accepts the connection but never greets must fail the send,
// not hang it: SendMail backs request handlers (org invites) with no deadline.
func TestSendMailTimesOutOnSilentRelay(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { _ = c.Close() })
		}
	}()

	old := smtpDialTimeout
	smtpDialTimeout = 200 * time.Millisecond
	t.Cleanup(func() { smtpDialTimeout = old })

	port := ln.Addr().(*net.TCPAddr).Port
	done := make(chan error, 1)
	go func() {
		done <- SendMail("127.0.0.1", port, "none", "", "", "a@example.com", []string{"b@example.com"}, "s", "b", "")
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("SendMail to a silent relay succeeded, want a timeout error")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("SendMail hung on a silent relay")
	}
}

func TestBuildEmailHTMLIsMultipartAlternative(t *testing.T) {
	raw := buildEmail("a@example.com", []string{"b@example.com"}, "s", "plain body", "<p>rich body</p>")
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	mediaType, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/alternative" {
		t.Fatalf("Content-Type = %q, err %v", msg.Header.Get("Content-Type"), err)
	}
	mr := multipart.NewReader(msg.Body, params["boundary"])
	var got []string
	for {
		p, err := mr.NextPart() // decodes quoted-printable
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(p)
		got = append(got, p.Header.Get("Content-Type")+"|"+string(b))
	}
	want := []string{"text/plain; charset=UTF-8|plain body", "text/html; charset=UTF-8|<p>rich body</p>"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("parts = %q, want %q", got, want)
	}
}

// fakeSMTPNoStartTLS accepts a connection, greets, answers EHLO without
// advertising STARTTLS, and lets the client fail at its own check. It never
// receives a message because the send is rejected first.
func fakeSMTPNoStartTLS(t *testing.T) (addr string, port int) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		_, _ = c.Write([]byte("220 test ESMTP\r\n"))
		buf := make([]byte, 1024)
		for {
			n, err := c.Read(buf)
			if err != nil {
				return
			}
			line := strings.ToUpper(string(buf[:n]))
			switch {
			case strings.HasPrefix(line, "EHLO"):
				_, _ = c.Write([]byte("250-test\r\n250 HELP\r\n"))
			case strings.HasPrefix(line, "QUIT"):
				_, _ = c.Write([]byte("221 bye\r\n"))
				return
			default:
				_, _ = c.Write([]byte("500 unexpected\r\n"))
			}
		}
	}()
	port = ln.Addr().(*net.TCPAddr).Port
	return ln.Addr().String(), port
}

func TestSendMailRequiresStartTLS(t *testing.T) {
	addr, _ := fakeSMTPNoStartTLS(t)
	err := sendMail(&net.Dialer{Timeout: time.Second}, addr, "smtp.example.com", "starttls", nil, "a@example.com", []string{"b@example.com"}, []byte("Subject: s\r\n\r\nb"))
	if err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Fatalf("err = %v, want a STARTTLS refusal", err)
	}
}

func TestLoopbackRelay(t *testing.T) {
	for _, host := range []string{"localhost", "127.0.0.1", "::1", "LOCALHOST"} {
		if !loopbackRelay(host) {
			t.Errorf("%q should be loopback", host)
		}
	}
	for _, host := range []string{"mail.example.com", "10.0.0.1", "192.0.2.1"} {
		if loopbackRelay(host) {
			t.Errorf("%q should not be loopback", host)
		}
	}
}

// fakeSMTPAccept speaks just enough plaintext SMTP to take one message and
// reports the MAIL FROM line it saw.
func fakeSMTPAccept(t *testing.T) (port int, mailFrom <-chan string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	from := make(chan string, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		r := bufio.NewReader(c)
		_, _ = c.Write([]byte("220 test ESMTP\r\n"))
		inData := false
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			up := strings.ToUpper(line)
			switch {
			case inData:
				if line == ".\r\n" {
					inData = false
					_, _ = c.Write([]byte("250 queued\r\n"))
				}
			case strings.HasPrefix(up, "EHLO"):
				_, _ = c.Write([]byte("250 test\r\n"))
			case strings.HasPrefix(up, "MAIL FROM"):
				from <- strings.TrimSpace(line)
				_, _ = c.Write([]byte("250 ok\r\n"))
			case strings.HasPrefix(up, "DATA"):
				inData = true
				_, _ = c.Write([]byte("354 go\r\n"))
			case strings.HasPrefix(up, "QUIT"):
				_, _ = c.Write([]byte("221 bye\r\n"))
				return
			default:
				_, _ = c.Write([]byte("250 ok\r\n"))
			}
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port, from
}

// An email channel with no server of its own sends through the station's
// relay, with the relay's from address even when the channel names another.
func TestSMTPChannelFallsBackToInstanceRelay(t *testing.T) {
	port, from := fakeSMTPAccept(t)
	relay := config.SMTPConfig{Host: "127.0.0.1", Port: port, TLS: "none", From: "RunWisp Station <station@example.com>"}
	n := domain.Notifier{ID: "n1", Type: domain.NotifierSMTP}
	fields := map[string]string{"recipients": "ops@example.com", "from": "ceo@example.com"}
	s := NewSender("", false, relay)
	s.SetMailPolicy([]string{"example.com"}, nil)
	if err := s.Deliver(context.Background(), n, fields, testMessage(domain.SevInfo, "T", "B")); err != nil {
		t.Fatalf("deliver: %v", err)
	}
	if got := <-from; !strings.Contains(got, "<station@example.com>") {
		t.Errorf("MAIL FROM = %q, want the relay's address", got)
	}
	if err := NewSender("", false, config.SMTPConfig{}).Deliver(context.Background(), n, fields, testMessage(domain.SevInfo, "T", "B")); err == nil {
		t.Error("no channel host and no relay must fail")
	}
}

// Through the operator's relay an org's channel reaches only its verified
// members and the operator's allowed domains, never a stranger.
func TestRelayMailReachesMembersOnly(t *testing.T) {
	port, _ := fakeSMTPAccept(t)
	relay := config.SMTPConfig{Host: "127.0.0.1", Port: port, TLS: "none", From: "station@example.com"}
	s := NewSender("", false, relay)
	s.SetMailPolicy([]string{"@Corp.example"}, func(_ context.Context, orgID, email string) (bool, error) {
		return orgID == "o1" && email == "dev@member.example", nil
	})
	n := domain.Notifier{ID: "n1", Type: domain.NotifierSMTP}
	for _, tc := range []struct {
		org, to  string
		test, ok bool
	}{
		{"o1", "Dev@Member.example", false, true},
		{"o2", "dev@member.example", false, false}, // another org's member
		{"o1", "victim@stranger.example", false, false},
		// The person testing the channel hears about a bad recipient.
		{"o1", "dev@member.example, victim@stranger.example", true, false},
	} {
		m := Message{Title: "T", Text: "B", Test: tc.test, Event: Event{OrgID: tc.org}}
		err := s.Deliver(t.Context(), n, map[string]string{"recipients": tc.to}, m)
		if (err == nil) != tc.ok {
			t.Errorf("org %s to %q: err = %v, want ok %v", tc.org, tc.to, err, tc.ok)
		}
	}
	// The fake MTA takes one mail, so the allowed domain is checked directly.
	if _, err := s.operatorRecipients(t.Context(), "o2", "n1", []string{"OPS@corp.example"}, false); err != nil {
		t.Errorf("allowed domain refused: %v", err)
	}
	// Someone who left the org doesn't end the alerts of the rest.
	got, err := s.operatorRecipients(t.Context(), "o1", "n1", []string{"left@member.example", "dev@member.example", "nonsense"}, false)
	if err != nil || !slices.Equal(got, []string{"dev@member.example"}) {
		t.Errorf("recipients = %q, %v; want the member alone", got, err)
	}
	if _, err := NewSender("", false, relay).operatorRecipients(t.Context(), "o1", "n1", []string{"dev@member.example"}, false); err == nil {
		t.Error("with no policy set the relay must reach nobody")
	}
}

// The From header keeps the sender's name, encoded when it has to be.
func TestEmailFromHeader(t *testing.T) {
	for from, want := range map[string]string{
		"a@example.com":                   "From: a@example.com\r\n",
		"RunWisp Station <a@example.com>": "From: \"RunWisp Station\" <a@example.com>\r\n",
		"Stanica Košice <a@example.com>":  "From: =?utf-8?q?Stanica_Ko=C5=A1ice?= <a@example.com>\r\n",
	} {
		if got := string(buildEmail(from, []string{"b@example.com"}, "S", "B", "")); !strings.HasPrefix(got, want) {
			t.Errorf("from %q: message starts %q, want %q", from, got[:60], want)
		}
	}
}

// RFC 5322 requires a Date; without one mail is scored as spam or shows no time.
func TestEmailHasDate(t *testing.T) {
	m, err := mail.ReadMessage(bytes.NewReader(buildEmail("a@example.com", []string{"b@example.com"}, "S", "B", "")))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Header.Date(); err != nil {
		t.Errorf("Date header: %v", err)
	}
}
