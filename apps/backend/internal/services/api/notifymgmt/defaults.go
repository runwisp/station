package notifymgmt

import (
	"context"
	"fmt"

	"github.com/runwisp/station-backend/internal/domain"
)

// DefaultInboxName is the display name of the in-app channel a new org
// starts with.
const DefaultInboxName = "In-app inbox"

// defaultRouteKinds are the events a new org's inbox shows before anyone
// configures notifications: things that went wrong, and the all-clears for
// them, which only follow a failure. run.succeeded is left out on purpose,
// as every cron task would flood the inbox. Migration 020 matches this
// list's JSON verbatim.
var defaultRouteKinds = []string{
	string(domain.KindRunFailed),
	string(domain.KindRunTimeout),
	string(domain.KindRunCrashed),
	string(domain.KindRunMissed),
	string(domain.KindRunQueueFull),
	string(domain.KindRunLate),
	string(domain.KindRunLongRunning),
	string(domain.KindRunRecovered),
	string(domain.KindRunnerOffline),
	string(domain.KindRunnerOnline),
	string(domain.KindRunnerTokenExpiring),
	string(domain.KindServiceFatal),
	string(domain.KindServiceDegraded),
	string(domain.KindServiceRecovered),
	string(domain.KindCheckInFailed),
	string(domain.KindCheckInMissed),
	string(domain.KindCheckInRecovered),
	string(domain.KindMachineMissed),
	string(domain.KindMachineRecovered),
}

// ProvisionOrg gives a new org an in-app channel and one routing rule
// sending failures to it (core.OrgProvisioner, run by orgmgmt.CreateOrg). It
// is idempotent, as provisioning is resumed after a partial failure: the
// channel is added only when the org has no in-app channel, and the rule
// only when it has no rules.
func (s *Service) ProvisionOrg(ctx context.Context, orgID string) error {
	repo, closeFn, err := s.open(ctx, orgID)
	if err != nil {
		return err
	}
	defer closeFn()

	notifiers, err := repo.ListNotifiers(ctx)
	if err != nil {
		return fmt.Errorf("notifymgmt: provision: %w", err)
	}
	inboxID := ""
	for _, n := range notifiers {
		if n.Type == domain.NotifierInApp {
			inboxID = n.ID
			break
		}
	}
	now := s.now()
	if inboxID == "" {
		n, err := repo.InsertNotifier(ctx, domain.Notifier{
			ID: s.idFunc(), Type: domain.NotifierInApp, Enabled: true, DisplayName: DefaultInboxName,
			Config: map[string]string{}, CreatedAt: now, UpdatedAt: now,
		})
		if err != nil {
			return fmt.Errorf("notifymgmt: provision inbox: %w", err)
		}
		inboxID = n.ID
	}
	routes, err := repo.ListNotificationRoutes(ctx)
	if err != nil {
		return fmt.Errorf("notifymgmt: provision: %w", err)
	}
	if len(routes) > 0 {
		return nil
	}
	if _, err := repo.InsertNotificationRoute(ctx, domain.NotificationRoute{
		ID: s.idFunc(), Enabled: true, Kinds: defaultRouteKinds, NotifierIDs: []string{inboxID},
		CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		return fmt.Errorf("notifymgmt: provision route: %w", err)
	}
	return nil
}
