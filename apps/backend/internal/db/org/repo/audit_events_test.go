package orgrepo

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
)

// Pages walk newest first through the cursor, filters narrow them, and each
// insert deletes the org's events older than its purge cutoff.
func TestAuditEventsPageFilterAndPurge(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	add := func(i int, action, actor string, purgeBefore time.Time) {
		t.Helper()
		if err := r.InsertAuditEvent(ctx, domain.AuditEvent{
			ID: fmt.Sprintf("e%02d", i), At: base.Add(time.Duration(i) * time.Hour),
			ActorUserID: actor, ActorKind: domain.AuditActorUser, ActorIP: "203.0.113.7",
			AuditEntry: domain.AuditEntry{Action: action, TargetKind: "task", TargetID: fmt.Sprintf("t%d", i%3), Details: map[string]any{"n": i}},
		}, purgeBefore); err != nil {
			t.Fatal(err)
		}
	}
	for i := 1; i <= 5; i++ {
		action := "task.update"
		if i%2 == 0 {
			action = "member.update"
		}
		add(i, action, "u1", time.Time{})
	}
	ids := func(f domain.AuditEventFilter) []string {
		t.Helper()
		got, err := r.ListAuditEvents(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, e := range got {
			out = append(out, e.ID)
		}
		return out
	}

	if got := ids(domain.AuditEventFilter{Limit: 2}); !slices.Equal(got, []string{"e05", "e04"}) {
		t.Fatalf("first page = %v", got)
	}
	if got := ids(domain.AuditEventFilter{Limit: 2, Before: "e04"}); !slices.Equal(got, []string{"e03", "e02"}) {
		t.Fatalf("second page = %v", got)
	}
	if got := ids(domain.AuditEventFilter{Limit: 10, ActionPrefix: "task."}); !slices.Equal(got, []string{"e05", "e03", "e01"}) {
		t.Fatalf("action filter = %v", got)
	}
	if got := ids(domain.AuditEventFilter{Limit: 10, TargetIDs: []string{"t1", "t2"}}); !slices.Equal(got, []string{"e05", "e04", "e02", "e01"}) {
		t.Fatalf("target filter = %v", got)
	}
	if got := ids(domain.AuditEventFilter{Limit: 10, ActorUserID: "nobody"}); len(got) != 0 {
		t.Fatalf("actor filter = %v", got)
	}
	got, err := r.ListAuditEvents(ctx, domain.AuditEventFilter{Limit: 1})
	if err != nil || got[0].Details["n"] != float64(5) || got[0].ActorKind != domain.AuditActorUser || got[0].ActorIP != "203.0.113.7" {
		t.Fatalf("round trip = %+v, %v", got, err)
	}

	// Retention: e01..e03 fall before the cutoff and go with the next write.
	add(6, "task.delete", "", base.Add(3*time.Hour+time.Minute))
	if got := ids(domain.AuditEventFilter{Limit: 10}); !slices.Equal(got, []string{"e06", "e05", "e04"}) {
		t.Fatalf("after purge = %v", got)
	}
}
