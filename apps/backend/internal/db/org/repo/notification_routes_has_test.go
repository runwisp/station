package orgrepo

import (
	"context"
	"testing"

	"github.com/runwisp/station-backend/internal/domain"
)

// TestHasEnabledNotificationRoutes: only an enabled route counts.
func TestHasEnabledNotificationRoutes(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	check := func(want bool) {
		t.Helper()
		got, err := r.HasEnabledNotificationRoutes(ctx)
		if err != nil || got != want {
			t.Fatalf("HasEnabledNotificationRoutes = %v, %v; want %v", got, err, want)
		}
	}

	check(false)
	if _, err := r.InsertNotificationRoute(ctx, domain.NotificationRoute{ID: "off"}); err != nil {
		t.Fatal(err)
	}
	check(false)
	if _, err := r.InsertNotificationRoute(ctx, domain.NotificationRoute{ID: "on", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	check(true)
}

// TestHasEnabledRouteListingKind: a catch-all (empty Kinds) route does not
// count for the opt-in run.started; only an enabled route listing it does.
func TestHasEnabledRouteListingKind(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	check := func(want bool) {
		t.Helper()
		got, err := r.HasEnabledRouteListingKind(ctx, string(domain.KindRunStarted))
		if err != nil || got != want {
			t.Fatalf("HasEnabledRouteListingKind = %v, %v; want %v", got, err, want)
		}
	}

	if _, err := r.InsertNotificationRoute(ctx, domain.NotificationRoute{ID: "all", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.InsertNotificationRoute(ctx, domain.NotificationRoute{ID: "failed", Enabled: true, Kinds: []string{"run.failed"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.InsertNotificationRoute(ctx, domain.NotificationRoute{ID: "off", Kinds: []string{"run.started"}}); err != nil {
		t.Fatal(err)
	}
	check(false)
	if _, err := r.InsertNotificationRoute(ctx, domain.NotificationRoute{ID: "on", Enabled: true, Kinds: []string{"run.failed", "run.started"}}); err != nil {
		t.Fatal(err)
	}
	check(true)
}
