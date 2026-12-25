package notifyx

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"net/mail"
	"slices"
	"strings"
)

// MemberEmail reports whether email is the verified address of one of the
// org's current members.
type MemberEmail func(ctx context.Context, orgID, email string) (bool, error)

// SetMailPolicy limits who email channels may reach through the operator's
// own mail (the RUNWISP_SMTP_* relay or sendmail): addresses in domains
// (RUNWISP_NOTIFY_MAIL_DOMAINS), or the verified addresses of the org's
// members. Without it those channels reach nobody. A channel with its own
// SMTP host mails anyone: that server is the org's, not the operator's.
func (s *Sender) SetMailPolicy(domains []string, member MemberEmail) {
	s.mailDomains = nil
	for _, d := range domains {
		if d = strings.ToLower(strings.TrimSpace(d)); d != "" {
			s.mailDomains = append(s.mailDomains, strings.TrimPrefix(d, "@"))
		}
	}
	s.member = member
}

// operatorRecipients returns the recipients that pass the mail policy: the
// operator's relay must not carry an org's mail to strangers, as any org admin
// can set recipients and the mail leaves from the operator's domain. The rest
// are dropped and logged, so someone who left the org doesn't end the alerts
// of those still in it. With nobody left it is an error, and strict (a test
// send, whose sender is there to read it) refuses any.
func (s *Sender) operatorRecipients(ctx context.Context, orgID, notifierID string, recipients []string, strict bool) ([]string, error) {
	var ok []string
	var refused error
	for _, r := range recipients {
		reason, err := s.refuseRecipient(ctx, orgID, r)
		if err != nil {
			return nil, err
		}
		if reason == nil {
			ok = append(ok, r)
			continue
		}
		refused = cmp.Or(refused, reason)
		slog.WarnContext(ctx, "notifyx: email recipient skipped", "orgId", orgID, "notifier", notifierID, "reason", reason)
	}
	if refused != nil && (strict || len(ok) == 0) {
		return nil, refused
	}
	return ok, nil
}

// refuseRecipient returns why the mail policy refuses recipient, nil when it
// passes. err is a failed check.
func (s *Sender) refuseRecipient(ctx context.Context, orgID, recipient string) (reason, err error) {
	a, err := mail.ParseAddress(recipient)
	if err != nil {
		return fmt.Errorf("recipient %q is not an email address", recipient), nil
	}
	addr := strings.ToLower(a.Address)
	if slices.Contains(s.mailDomains, addr[strings.LastIndexByte(addr, '@')+1:]) {
		return nil, nil
	}
	if s.member != nil {
		ok, err := s.member(ctx, orgID, addr)
		if err != nil {
			return nil, fmt.Errorf("check recipient %s: %w", addr, err)
		}
		if ok {
			return nil, nil
		}
	}
	return fmt.Errorf("recipient %s is not a verified member of this org; mail through the station's server reaches members only (or set this channel's own SMTP host)", addr), nil
}
