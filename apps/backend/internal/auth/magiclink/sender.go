package magiclink

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/config"
	"github.com/runwisp/station-backend/internal/platform/notifyx"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/util"
)

// ErrEmailDisabled is returned by sendMail when SMTP is unconfigured.
// Callers decide whether to swallow it (forgot-password, invite: fine to
// degrade silently) or propagate it (signup verification, where the
// operator wired the system to require delivery and a missed send is a
// hard failure).
var ErrEmailDisabled = errors.New("magiclink: SMTP not configured")

// VerificationRepo is the subset of platformrepo.Repo used by Sender.
type VerificationRepo interface {
	InsertVerification(ctx context.Context, v domain.Verification) (domain.Verification, error)
	GetVerificationByValue(ctx context.Context, identifier, value string, now time.Time) (domain.Verification, error)
	DeleteVerification(ctx context.Context, id string) error
	DeleteVerificationsByIdentifier(ctx context.Context, identifier string) error
	DeleteExpiredVerifications(ctx context.Context, now time.Time) error
}

// Sender issues and verifies magic-link tokens backed by the verifications table.
type Sender struct {
	repo  VerificationRepo
	smtp  config.SMTPConfig
	auth  config.AuthConfig
	clock timex.Clock
}

// NewSender constructs a Sender.
func NewSender(repo VerificationRepo, smtpCfg config.SMTPConfig, authCfg config.AuthConfig, clock timex.Clock) *Sender {
	return &Sender{repo: repo, smtp: smtpCfg, auth: authCfg, clock: clock}
}

// issueToken cleans up all expired tokens, generates a fresh signed
// token valid for ttl, and persists the verification row. op is the error-wrap
// label ("send", "send reset", …) so each caller keeps its distinct error path.
func (s *Sender) issueToken(ctx context.Context, op, identifier string, ttl time.Duration, now time.Time) (string, error) {
	expiresAt := now.Add(ttl)

	if err := s.repo.DeleteExpiredVerifications(ctx, now); err != nil {
		return "", fmt.Errorf("magiclink: %s: cleanup: %w", op, err)
	}

	fullToken := generate([]byte(s.auth.SecretKey), identifier, expiresAt)

	id := util.NewULID()
	v := domain.Verification{
		ID:         id,
		Identifier: identifier,
		Value:      TokenHash(fullToken),
		ExpiresAt:  expiresAt,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	if _, err := s.repo.InsertVerification(ctx, v); err != nil {
		return "", fmt.Errorf("magiclink: %s: insert: %w", op, err)
	}
	return fullToken, nil
}

// The password-reset and email-verification tokens carry their purpose in the
// identifier, so a link mailed for one can't be redeemed as the other.
func resetIdentifier(email string) string { return "reset:" + email }

// verifyIdentifier also names the account the link was minted for: a link
// proves the inbox for that account only, never for whichever account holds
// the address by the time it is clicked.
func verifyIdentifier(userID, email string) string { return verifyPrefix + userID + ":" + email }

const verifyPrefix = "verify:"

// ParseVerifyIdentifier is the account and address an email-verification
// token was minted for; ok is false for any other identifier.
func ParseVerifyIdentifier(s string) (userID, email string, ok bool) {
	rest, ok := strings.CutPrefix(s, verifyPrefix)
	if !ok {
		return "", "", false
	}
	return strings.Cut(rest, ":")
}

// VerifyPasswordReset checks a password-reset token for email and consumes it.
func (s *Sender) VerifyPasswordReset(ctx context.Context, email, token string) error {
	return s.consume(ctx, resetIdentifier(email), token)
}

// VerifyEmailToken checks an email-verification token minted for userID's
// email and consumes it.
func (s *Sender) VerifyEmailToken(ctx context.Context, userID, email, token string) error {
	return s.consume(ctx, verifyIdentifier(userID, email), token)
}

// consume checks token for identifier, enforces HMAC integrity, and deletes
// the verification row (single-use).
func (s *Sender) consume(ctx context.Context, identifier, token string) error {
	now := s.clock.Now().UTC()

	row, err := s.repo.GetVerificationByValue(ctx, identifier, TokenHash(token), now)
	if err != nil {
		return fmt.Errorf("magiclink: verify: lookup: %w", err)
	}

	if err := verify([]byte(s.auth.SecretKey), identifier, token, row.ExpiresAt, now); err != nil {
		return err
	}

	if err := s.repo.DeleteVerification(ctx, row.ID); err != nil {
		return fmt.Errorf("magiclink: verify: delete: %w", err)
	}
	return nil
}

// SendPasswordReset issues a reset token and emails a link to
// {dashURL}/reset-password?token=...&email=... .
func (s *Sender) SendPasswordReset(ctx context.Context, email, dashURL string) error {
	now := s.clock.Now().UTC()
	fullToken, err := s.issueToken(ctx, "send reset", resetIdentifier(email), s.auth.MagicLinkTTL, now)
	if err != nil {
		return err
	}

	link := emailLink(dashURL, "/reset-password", fullToken, email)
	body := fmt.Sprintf("Click to reset your RunWisp password:\n\n%s\n\nThis link expires in %s.", link, readableTTL(s.auth.MagicLinkTTL))
	if err := s.sendMail(email, "Reset your RunWisp password", body, ""); err != nil {
		return fmt.Errorf("magiclink: send reset: smtp: %w", err)
	}
	return nil
}

// SendOrgInvite issues a long-lived invite token (default 168h, see
// AuthConfig.InviteTTL) for (orgID, email) and emails a link to
// {dashURL}/invite/{token} (the dash route /invite/[id]). The expiry is shown
// on loc's wall clock (the inviter's time zone). Returns the full token string
// so callers can drive an end-to-end accept flow.
//
// When no email can be sent (SMTP unconfigured, or no dashURL to build the
// link from) the token is still persisted and returned together with
// ErrEmailDisabled, so the caller can hand the accept link (InviteLink) to the
// inviter instead of failing the invite.
//
// The verifications row's identifier is "invite:{orgID}:{normalizedEmail}",
// chosen so multiple in-flight invites for the same address but different orgs
// coexist without colliding with the password-reset / email-verify
// identifiers ("reset:{email}", "verify:{email}").
func (s *Sender) SendOrgInvite(ctx context.Context, orgID, orgName, email, dashURL string, loc *time.Location) (string, error) {
	now := s.clock.Now().UTC()
	identifier := OrgInviteIdentifier(orgID, email)
	// A re-invite replaces the earlier links: they were sent for an invite
	// that may have granted something else, or been withdrawn.
	if err := s.RevokeOrgInvite(ctx, orgID, email); err != nil {
		return "", err
	}
	fullToken, err := s.issueToken(ctx, "send invite", identifier, s.auth.InviteTTL, now)
	if err != nil {
		return "", err
	}

	if dashURL == "" {
		return fullToken, ErrEmailDisabled
	}
	mail := inviteEmail{
		OrgName: orgName,
		Email:   email,
		Link:    InviteLink(dashURL, fullToken),
		Expires: formatExpiry(now.Add(s.auth.InviteTTL), loc),
	}
	html, err := mail.html()
	if err != nil {
		return "", err
	}
	subject := fmt.Sprintf("You're invited to %s on RunWisp", orgName)
	if err := s.sendMail(email, subject, mail.text(), html); err != nil {
		if errors.Is(err, ErrEmailDisabled) {
			return fullToken, ErrEmailDisabled
		}
		return "", fmt.Errorf("magiclink: send invite: smtp: %w", err)
	}
	return fullToken, nil
}

// RevokeOrgInvite deletes every token of the invite for (orgID, email), so a
// withdrawn or declined invite's links stop working: they would otherwise
// still sign up an account on an invite-only station, or accept a later
// invite to the same address.
func (s *Sender) RevokeOrgInvite(ctx context.Context, orgID, email string) error {
	if err := s.repo.DeleteVerificationsByIdentifier(ctx, OrgInviteIdentifier(orgID, email)); err != nil {
		return fmt.Errorf("magiclink: revoke invite: %w", err)
	}
	return nil
}

// ReissueOrgInvite replaces every token of the invite for (orgID, email)
// with a fresh one and returns it, sending no mail: links handed out earlier
// stop working.
func (s *Sender) ReissueOrgInvite(ctx context.Context, orgID, email string) (string, error) {
	if err := s.RevokeOrgInvite(ctx, orgID, email); err != nil {
		return "", err
	}
	return s.issueToken(ctx, "reissue invite", OrgInviteIdentifier(orgID, email), s.auth.InviteTTL, s.clock.Now().UTC())
}

// emailLink is {dashURL}{path}?token=...&email=... with both values
// query-escaped: an unescaped plus-address (a+b@x) would arrive as "a b@x".
func emailLink(dashURL, path, token, email string) string {
	return dashURL + path + "?" + url.Values{"token": {token}, "email": {email}}.Encode()
}

// InviteLink is the dashboard accept URL for an invite token. With an empty
// dashURL it is the root-relative path, which the dashboard resolves against
// its own origin.
func InviteLink(dashURL, token string) string {
	return dashURL + "/invite/" + url.PathEscape(token)
}

// VerifyTokenForIdentifier checks the HMAC of fullToken against identifier,
// using the row's expiresAt. It does not touch the database. Useful when the
// caller has already loaded the verifications row by token-prefix lookup
// (e.g. POST /invites/accept where only the token is supplied in the body).
func (s *Sender) VerifyTokenForIdentifier(identifier, fullToken string, expiresAt, now time.Time) error {
	if err := verify([]byte(s.auth.SecretKey), identifier, fullToken, expiresAt, now); err != nil {
		return err
	}
	return nil
}

// OrgInviteIdentifier formats the verifications row identifier for an invite
// token.
func OrgInviteIdentifier(orgID, email string) string {
	return orgInvitePrefix + orgID + ":" + email
}

// ParseOrgInviteIdentifier is the inverse of OrgInviteIdentifier; ok is false
// for any other identifier.
func ParseOrgInviteIdentifier(s string) (orgID, email string, ok bool) {
	rest, ok := strings.CutPrefix(s, orgInvitePrefix)
	if !ok {
		return "", "", false
	}
	orgID, email, _ = strings.Cut(rest, ":")
	return orgID, email, orgID != "" && email != ""
}

const orgInvitePrefix = "invite:"

// EmailVerificationTTL is how long an email-verification link stays valid.
// Longer than the reset links (RUNWISP_AUTH_MAGIC_LINK_TTL): a
// new user may not open the mail for a while, and the link only proves they
// own the inbox, it signs nobody in.
const EmailVerificationTTL = 48 * time.Hour

// SendEmailVerification issues a verification token for userID's email and
// emails a link to {dashURL}/verify-email?token=...&email=... .
func (s *Sender) SendEmailVerification(ctx context.Context, userID, email, dashURL string) error {
	now := s.clock.Now().UTC()
	fullToken, err := s.issueToken(ctx, "send verify", verifyIdentifier(userID, email), EmailVerificationTTL, now)
	if err != nil {
		return err
	}

	link := emailLink(dashURL, "/verify-email", fullToken, email)
	// Anyone can put any address on an account they create, so the mail
	// says so: a recipient who didn't sign up must not confirm the address
	// for a stranger's account (invites to it would then go to that account).
	body := fmt.Sprintf("A RunWisp account at %s was signed up with this address, or changed to it.\n\n"+
		"If that was you, confirm the address:\n\n%s\n\n"+
		"If it wasn't you, ignore this email and don't open the link. The link expires in 48 hours.", dashURL, link)
	if err := s.sendMail(email, "Confirm your RunWisp email address", body, ""); err != nil {
		return fmt.Errorf("magiclink: send verify: smtp: %w", err)
	}
	return nil
}

// SendAccountExists tells the owner of email that someone tried to sign up
// with it. Signup sends it instead of a verification link when the address
// already has an account, so the response can't reveal which addresses do.
func (s *Sender) SendAccountExists(_ context.Context, email, dashURL string) error {
	body := fmt.Sprintf("Someone tried to create a RunWisp account with this email address, "+
		"which already has one. If it was you, sign in at %s/login "+
		"or reset your password at %s/forgot-password. Otherwise you can ignore this email.", dashURL, dashURL)
	if err := s.sendMail(email, "Your RunWisp account", body, ""); err != nil {
		return fmt.Errorf("magiclink: send account exists: smtp: %w", err)
	}
	return nil
}

// SendEmailChanged tells an account's previous address that the account moved
// to newEmail, so a takeover doesn't go unnoticed: password resets go to the
// new address from now on. pending: it moves once newEmail is verified, and a
// new password stops that.
func (s *Sender) SendEmailChanged(_ context.Context, oldEmail, newEmail string, pending bool) error {
	subject := "Your RunWisp email address was changed"
	body := fmt.Sprintf("The email address of your RunWisp account was changed from %s to %s. "+
		"If you didn't change it, someone else has access to your account: "+
		"contact your RunWisp administrator.", oldEmail, newEmail)
	if pending {
		subject = "Your RunWisp email address is about to change"
		body = fmt.Sprintf("The email address of your RunWisp account changes from %s to %s once the new address is confirmed. "+
			"Until then you sign in with this one. "+
			"If you didn't ask for this, someone else has access to your account: "+
			"reset your password right away, which also stops the change.", oldEmail, newEmail)
	}
	if err := s.sendMail(oldEmail, subject, body, ""); err != nil {
		return fmt.Errorf("magiclink: send email changed: smtp: %w", err)
	}
	return nil
}

func (s *Sender) sendMail(to, subject, body, html string) error {
	if s.smtp.Host == "" {
		return ErrEmailDisabled
	}
	// Not net/smtp.SendMail: it has no timeout, so a relay port the host
	// silently drops would hang the request (and the inviter's spinner) forever.
	return notifyx.SendMail(s.smtp.Host, s.smtp.Port, s.smtp.TLS, s.smtp.Username, s.smtp.Password, s.smtp.From, []string{to}, subject, body, html)
}

// readableTTL words a link lifetime for an email: "15 minutes", "2 hours",
// "1 hour 30 minutes" (a Duration's own String reads "15m0s").
func readableTTL(d time.Duration) string {
	unit := func(n int, one string) string {
		if n == 1 {
			return "1 " + one
		}
		return fmt.Sprintf("%d %ss", n, one)
	}
	h, m := int(d.Hours()), int(d.Minutes())%60
	switch {
	case h == 0:
		return unit(max(m, 1), "minute")
	case m == 0:
		return unit(h, "hour")
	}
	return unit(h, "hour") + " " + unit(m, "minute")
}
