package authsvc

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/auth/magiclink"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/testutil/platformfake"
)

// fakeRepo notes whose API tokens a call revoked everywhere.
type fakeRepo struct {
	*platformfake.Repo
	apiTokensRevoked []string
}

func newFakeRepo() *fakeRepo { return &fakeRepo{Repo: platformfake.New()} }

func (f *fakeRepo) DeleteAPITokensByCreatorAll(ctx context.Context, userID string) error {
	f.apiTokensRevoked = append(f.apiTokensRevoked, userID)
	return f.Repo.DeleteAPITokensByCreatorAll(ctx, userID)
}

// verifyLink adds the row behind a verification link carrying token, mailed to
// email for userID.
func (f *fakeRepo) verifyLink(userID, email, token string) {
	f.Verifications[token] = domain.Verification{
		ID: token, Identifier: "verify:" + userID + ":" + email,
		Value: magiclink.TokenHash(token), ExpiresAt: time.Now().Add(1000 * time.Hour),
	}
}

// fakeSender records the last call but never sends real email. The service
// sends mail from goroutines (mailLater), so the send methods lock mu; tests
// read the counters after svc.mails.Wait().
type fakeSender struct {
	mu               sync.Mutex
	verifyOK         bool
	resetCalls       int
	verifyCalls      int
	existsCalls      int
	changedFrom      []string
	verifyErr        error
	verifySendErr    error
	identifierVerify func(identifier, fullToken string, expiresAt, now time.Time) error
	resetHold        chan struct{} // when set, SendPasswordReset waits for it
}

func (s *fakeSender) VerifyPasswordReset(ctx context.Context, email, token string) error {
	return s.verify(ctx, email, token)
}

func (s *fakeSender) VerifyEmailToken(ctx context.Context, _, email, token string) error {
	return s.verify(ctx, email, token)
}

func (s *fakeSender) verify(_ context.Context, _, _ string) error {
	if !s.verifyOK {
		if s.verifyErr != nil {
			return s.verifyErr
		}
		return errors.New("fake: invalid token")
	}
	return nil
}

func (s *fakeSender) SendPasswordReset(_ context.Context, _, _ string) error {
	if s.resetHold != nil {
		<-s.resetHold
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resetCalls++
	return nil
}

func (s *fakeSender) SendEmailVerification(_ context.Context, _, _, _ string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.verifyCalls++
	return s.verifySendErr
}

func (s *fakeSender) SendAccountExists(_ context.Context, _, _ string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.existsCalls++
	return nil
}

func (s *fakeSender) SendEmailChanged(_ context.Context, oldEmail, _ string, _ bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.changedFrom = append(s.changedFrom, oldEmail)
	return nil
}

func (s *fakeSender) VerifyTokenForIdentifier(identifier, fullToken string, expiresAt, now time.Time) error {
	if s.identifierVerify != nil {
		return s.identifierVerify(identifier, fullToken, expiresAt, now)
	}
	return nil
}
