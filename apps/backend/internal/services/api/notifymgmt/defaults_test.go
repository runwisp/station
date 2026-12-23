package notifymgmt

import (
	"context"
	"slices"
	"testing"

	"github.com/runwisp/station-backend/internal/testutil/orgfake"

	"github.com/runwisp/station-backend/internal/domain"
)

// A new org gets an in-app channel and one rule sending failures to it, and
// provisioning again (a resumed CreateOrg) adds nothing.
func TestProvisionOrgSeedsInboxAndFailureRoute(t *testing.T) {
	repo := orgfake.NewNotifyRepo()
	svc := newService(t, repo)
	ctx := context.Background()
	for range 2 {
		if err := svc.ProvisionOrg(ctx, "org1"); err != nil {
			t.Fatal(err)
		}
	}
	notifiers, _ := repo.ListNotifiers(ctx)
	routes, _ := repo.ListNotificationRoutes(ctx)
	if len(notifiers) != 1 || notifiers[0].Type != domain.NotifierInApp || !notifiers[0].Enabled {
		t.Fatalf("notifiers = %+v, want one enabled in-app channel", notifiers)
	}
	if len(routes) != 1 || !routes[0].Enabled || !slices.Equal(routes[0].NotifierIDs, []string{notifiers[0].ID}) {
		t.Fatalf("routes = %+v, want one enabled rule to the inbox", routes)
	}
	if slices.Contains(routes[0].Kinds, string(domain.KindRunSucceeded)) || !slices.Contains(routes[0].Kinds, string(domain.KindRunFailed)) {
		t.Fatalf("kinds = %v, want failures only", routes[0].Kinds)
	}
	if err := validateRoute(routes[0]); err != nil {
		t.Fatalf("default route is invalid: %v", err)
	}
}
