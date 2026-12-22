package notifymgmt

import (
	"context"
	"errors"
	"testing"

	"github.com/runwisp/station-backend/internal/testutil/orgfake"
)

// An org holds at most maxOrgNotifiers channels and maxOrgRoutes rules.
func TestNotifierAndRouteCounts(t *testing.T) {
	svc := newService(t, orgfake.NewNotifyRepo())
	ctx := context.Background()
	in := CreateNotifierInput{OrgID: "o", Type: "inapp", Enabled: true}
	n, err := svc.CreateNotifier(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	for range maxOrgNotifiers - 1 {
		if _, err := svc.CreateNotifier(ctx, in); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.CreateNotifier(ctx, in); !errors.Is(err, ErrNotifierLimit) {
		t.Fatalf("channel past the cap: err = %v, want ErrNotifierLimit", err)
	}
	route := RouteInput{OrgID: "o", Enabled: true, Kinds: []string{"run.failed"}, MinSeverity: "warn", NotifierIDs: []string{n.ID}}
	for range maxOrgRoutes {
		if _, err := svc.CreateRoute(ctx, route); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.CreateRoute(ctx, route); !errors.Is(err, ErrRouteLimit) {
		t.Fatalf("rule past the cap: err = %v, want ErrRouteLimit", err)
	}
}
