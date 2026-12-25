package notifymgmt

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/notifyx"
)

// Deliverer sends one message through an outbound channel (notifyx.Sender).
type Deliverer interface {
	Deliver(ctx context.Context, n domain.Notifier, fields map[string]string, m notifyx.Message) error
}

var (
	ErrTestUnsupported = errors.New("notifymgmt: in-app channels deliver to the inbox; there is nothing to test")
	ErrTestFailed      = errors.New("notifymgmt: test delivery failed")
	ErrTestLimited     = errors.New("notifymgmt: too many test notifications")
)

// testKind is the event kind of a test message. No rule can match it.
const testKind = "test"

// testTimeout bounds a test send so a slow channel can't hold the request.
const testTimeout = 20 * time.Second

// maxTests per org per testWindow: test sends skip routing and coalescing,
// and email ones go out through the operator's relay, so an org can't turn
// the button into a spam cannon.
const (
	maxTests   = 20
	testWindow = 10 * time.Minute
)

// Limiter counts attempts per key and bucket in fixed windows
// (memstate.RateLimiter).
type Limiter interface {
	Allow(ctx context.Context, key, bucket string, limit int, window time.Duration) (bool, time.Duration, error)
}

// SetTestLimiter caps test sends per org. Without one they aren't limited.
func (s *Service) SetTestLimiter(l Limiter) { s.tests = l }

// TestNotifier sends a test message through one channel now, bypassing
// routing and coalescing, and reports the channel's own error.
func (s *Service) TestNotifier(ctx context.Context, orgID, id string) error {
	if s.deliverer == nil {
		return ErrTestUnsupported
	}
	repo, closeFn, err := s.open(ctx, orgID)
	if err != nil {
		return err
	}
	n, err := repo.GetNotifierByID(ctx, id)
	closeFn()
	if err != nil {
		return core.NotFoundAs(err, ErrNotifierNotFound)
	}
	if n.Type == domain.NotifierInApp {
		return ErrTestUnsupported
	}
	if s.tests != nil {
		if ok, _, err := s.tests.Allow(ctx, orgID, "notifier-test", maxTests, testWindow); err == nil && !ok {
			return ErrTestLimited
		}
	}
	s.record(ctx, orgID, "notifier.test", "notifier", n.ID, n.DisplayName)
	fields, err := notifyx.Fields(n, s.box)
	if errors.Is(err, notifyx.ErrSecretsDisabled) {
		return ErrSecretsDisabled
	} else if err != nil {
		return fmt.Errorf("%w: %v", ErrTestFailed, err)
	}
	ctx, cancel := context.WithTimeout(ctx, testTimeout)
	defer cancel()
	if err := s.deliverer.Deliver(ctx, n, fields, notifyx.Message{
		Title: "RunWisp Station test notification",
		Text:  "This channel is set up correctly: RunWisp Station can reach it.",
		Event: notifyx.Event{
			ID: s.idFunc(), Kind: testKind, Severity: domain.SevInfo, OccurredAt: s.now(), Count: 1, OrgID: orgID,
		},
		// One per channel, so testing again doesn't open another incident.
		Test:     true,
		Incident: orgID + "/" + testKind + "/" + n.ID,
	}); err != nil {
		return fmt.Errorf("%w: %v", ErrTestFailed, err)
	}
	return nil
}
