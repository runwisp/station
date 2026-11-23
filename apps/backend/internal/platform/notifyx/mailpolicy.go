package notifyx

import (
	"context"
	"fmt"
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

// checkOperatorRecipients refuses the send unless every recipient passes the
// mail policy. The operator's relay must not carry an org's mail to strangers:
// any org admin can set recipients, and the mail leaves from the operator's
// domain.
func (s *Sender) checkOperatorRecipients(ctx context.Context, orgID string, recipients []string) error {
	for _, r := range recipients {
		a, err := mail.ParseAddress(r)
		if err != nil {
			return fmt.Errorf("recipient %q is not an email address", r)
		}
		addr := strings.ToLower(a.Address)
		if slices.Contains(s.mailDomains, addr[strings.LastIndexByte(addr, '@')+1:]) {
			continue
		}
		if s.member != nil {
			ok, err := s.member(ctx, orgID, addr)
			if err != nil {
				return fmt.Errorf("check recipient %s: %w", addr, err)
			}
			if ok {
				continue
			}
		}
		return fmt.Errorf("recipient %s is not a verified member of this org; mail through the station's server reaches members only (or set this channel's own SMTP host)", addr)
	}
	return nil
}
