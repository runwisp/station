package magiclink

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/config"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

type recordingRepo struct{ inserted []domain.Verification }

func (r *recordingRepo) InsertVerification(_ context.Context, v domain.Verification) (domain.Verification, error) {
	r.inserted = append(r.inserted, v)
	return v, nil
}
func (r *recordingRepo) GetVerificationByValue(context.Context, string, string, time.Time) (domain.Verification, error) {
	return domain.Verification{}, errors.New("not found")
}
func (r *recordingRepo) DeleteVerification(context.Context, string) error              { return nil }
func (r *recordingRepo) DeleteExpiredVerifications(context.Context, time.Time) error   { return nil }
func (r *recordingRepo) DeleteVerificationsByIdentifier(context.Context, string) error { return nil }

func TestEmailLinkEscapesPlusAddress(t *testing.T) {
	got := emailLink("https://s.example", "/verify-email", "tok.sig", "a+b@x.test")
	if want := "https://s.example/verify-email?email=a%2Bb%40x.test&token=tok.sig"; got != want {
		t.Errorf("link = %q, want %q", got, want)
	}
}

// A verification mail must outlive the 15-minute sign-in/reset TTL.
func TestEmailVerificationUsesItsOwnTTL(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	repo := &recordingRepo{}
	s := NewSender(repo, config.SMTPConfig{}, config.AuthConfig{SecretKey: "k", MagicLinkTTL: 15 * time.Minute}, timex.NewFakeAt(now))
	if err := s.SendEmailVerification(context.Background(), "u1", "a@x.test", "https://s.example"); !errors.Is(err, ErrEmailDisabled) {
		t.Fatalf("err = %v, want ErrEmailDisabled (no SMTP)", err)
	}
	if len(repo.inserted) != 1 || !repo.inserted[0].ExpiresAt.Equal(now.Add(EmailVerificationTTL)) {
		t.Fatalf("inserted = %+v, want one row expiring at now+%s", repo.inserted, EmailVerificationTTL)
	}
}

func TestReadableTTL(t *testing.T) {
	for d, want := range map[time.Duration]string{
		15 * time.Minute: "15 minutes", time.Minute: "1 minute", 30 * time.Second: "1 minute",
		time.Hour: "1 hour", 48 * time.Hour: "48 hours", 90 * time.Minute: "1 hour 30 minutes",
	} {
		if got := readableTTL(d); got != want {
			t.Errorf("readableTTL(%v) = %q, want %q", d, got, want)
		}
	}
}

// memRepo keeps verification rows in memory, keyed like the real lookup.
type memRepo struct{ rows []domain.Verification }

func (r *memRepo) InsertVerification(_ context.Context, v domain.Verification) (domain.Verification, error) {
	r.rows = append(r.rows, v)
	return v, nil
}
func (r *memRepo) GetVerificationByValue(_ context.Context, identifier, value string, now time.Time) (domain.Verification, error) {
	for _, v := range r.rows {
		if v.Identifier == identifier && v.Value == value && v.ExpiresAt.After(now) {
			return v, nil
		}
	}
	return domain.Verification{}, errors.New("not found")
}
func (r *memRepo) DeleteVerification(context.Context, string) error              { return nil }
func (r *memRepo) DeleteExpiredVerifications(context.Context, time.Time) error   { return nil }
func (r *memRepo) DeleteVerificationsByIdentifier(context.Context, string) error { return nil }

// A reset link must not verify an email, and a verification link must not
// reset a password: the purpose is part of the identifier.
func TestTokensAreBoundToTheirPurpose(t *testing.T) {
	repo := &memRepo{}
	s := NewSender(repo, config.SMTPConfig{}, config.AuthConfig{SecretKey: "k", MagicLinkTTL: 15 * time.Minute}, timex.NewFakeAt(time.Now()))
	ctx := context.Background()
	reset, err := s.issueToken(ctx, "t", resetIdentifier("a@x.test"), time.Hour, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	verifyTok, err := s.issueToken(ctx, "t", verifyIdentifier("u1", "a@x.test"), time.Hour, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if s.VerifyEmailToken(ctx, "u1", "a@x.test", reset) == nil {
		t.Error("a reset token verified an email")
	}
	if s.VerifyPasswordReset(ctx, "a@x.test", verifyTok) == nil {
		t.Error("a verification token reset a password")
	}
	if err := s.VerifyPasswordReset(ctx, "a@x.test", reset); err != nil {
		t.Errorf("reset token for reset: %v", err)
	}
	// A link minted for one account never verifies another that holds the
	// same address later.
	if s.VerifyEmailToken(ctx, "u2", "a@x.test", verifyTok) == nil {
		t.Error("a verification token verified another account")
	}
	if err := s.VerifyEmailToken(ctx, "u1", "a@x.test", verifyTok); err != nil {
		t.Errorf("verify token for verify: %v", err)
	}
}
