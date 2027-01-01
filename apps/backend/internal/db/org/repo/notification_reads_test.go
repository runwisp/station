package orgrepo

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
)

// Read state is per user, and a repeat occurrence re-surfaces a row for
// everyone who read it before.
func TestNotificationReadStateIsPerUser(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	at := time.UnixMilli(1_700_000_000_000)
	for _, id := range []string{"a", "b"} {
		if _, err := r.InsertNotification(ctx, domain.Notification{
			ID: id, Fingerprint: id, Kind: "k", Severity: "info", Title: id, CreatedAt: at, LastOccurredAt: at,
		}); err != nil {
			t.Fatal(err)
		}
	}
	unread := func(user string) int64 {
		t.Helper()
		n, err := r.CountUnreadNotifications(ctx, user, nil)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}

	if err := r.MarkNotificationRead(ctx, "alice", nil, "a", at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if got, want := [2]int64{unread("alice"), unread("bob")}, [2]int64{1, 2}; got != want {
		t.Fatalf("unread alice/bob = %v, want %v", got, want)
	}
	rows, err := r.ListNotifications(ctx, "alice", nil, domain.NotificationFilter{}, 10, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range rows {
		if (n.ID == "a") != (n.ReadAt != nil) {
			t.Fatalf("alice sees %s read=%v", n.ID, n.ReadAt != nil)
		}
	}

	repeat := domain.Notification{ID: "a", LastOccurredAt: at.Add(time.Hour), Title: "a", TaskName: "new", TaskID: "t-new", ExecutionID: "x-new", RunnerID: "r-new"}
	row, err := r.CoalesceNotification(ctx, repeat)
	if err != nil {
		t.Fatal(err)
	}
	if row.TaskName != "new" || row.TaskID != "t-new" || row.ExecutionID != "x-new" || row.RunnerID != "r-new" {
		t.Errorf("a repeat left the row about %s, run %s: want the newest", row.TaskID, row.ExecutionID)
	}
	if got := unread("alice"); got != 2 {
		t.Fatalf("a repeat didn't re-surface the row for alice: unread %d", got)
	}
	// ...and moves it to the top, ahead of the newer "b"; the cursor follows.
	first, err := r.ListNotifications(ctx, "alice", nil, domain.NotificationFilter{}, 1, "")
	if err != nil || len(first) != 1 || first[0].ID != "a" {
		t.Fatalf("first page = %+v, %v; want the repeated a on top", first, err)
	}
	next, err := r.ListNotifications(ctx, "alice", nil, domain.NotificationFilter{}, 10, "a")
	if err != nil || len(next) != 1 || next[0].ID != "b" {
		t.Fatalf("page after a = %+v, %v; want b", next, err)
	}

	if err := r.MarkAllNotificationsRead(ctx, "bob", nil, at.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := r.MarkNotificationUnread(ctx, "bob", nil, "b"); err != nil {
		t.Fatal(err)
	}
	if got, want := [2]int64{unread("alice"), unread("bob")}, [2]int64{2, 1}; got != want {
		t.Fatalf("unread alice/bob = %v, want %v", got, want)
	}
	if err := r.MarkNotificationRead(ctx, "bob", nil, "missing", at); err == nil {
		t.Fatal("marking a missing row read succeeded")
	}
}

// A caller whose task and runner access is scoped sees, counts and marks only
// the rows about tasks and runners it can read, plus those about neither; a
// row out of scope reads as absent.
func TestNotificationInboxNarrowsToScope(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	at := time.UnixMilli(1_700_000_000_000)
	for i, n := range []domain.Notification{
		{ID: "mine", TaskID: "t1", RunnerID: "r1"},
		{ID: "other-task", TaskID: "t2", RunnerID: "r1"},
		{ID: "runner-task", TaskID: "t3", RunnerID: "r9"},
		{ID: "my-runner", RunnerID: "r2"},
		{ID: "other-runner", RunnerID: "r1"},
		{ID: "org"},
	} {
		n.Fingerprint, n.Kind, n.Severity, n.Title = n.ID, "k", "info", n.ID
		n.CreatedAt, n.LastOccurredAt = at.Add(time.Duration(i)*time.Second), at.Add(time.Duration(i)*time.Second)
		if _, err := r.InsertNotification(ctx, n); err != nil {
			t.Fatal(err)
		}
	}
	scope := &domain.NotificationScope{
		Tasks:     &domain.TaskScope{TaskIDs: []string{"t1"}, RunnerIDs: []string{"r9"}},
		RunnerIDs: []string{"r2"},
	}
	visible := []string{"org", "my-runner", "runner-task", "mine"}

	list := func(sc *domain.NotificationScope, limit int, before string) []string {
		t.Helper()
		rows, err := r.ListNotifications(ctx, "u", sc, domain.NotificationFilter{}, limit, before)
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, n := range rows {
			out = append(out, n.ID)
		}
		return out
	}
	if got := list(scope, 10, ""); !slices.Equal(got, visible) {
		t.Fatalf("scoped list = %v, want %v", got, visible)
	}
	// Pagination runs over the scoped rows, not a filtered page.
	if got := list(scope, 2, "my-runner"); !slices.Equal(got, visible[2:]) {
		t.Fatalf("scoped page after my-runner = %v, want %v", got, visible[2:])
	}
	if got := list(nil, 10, ""); len(got) != 6 {
		t.Fatalf("unscoped list = %v, want all 6", got)
	}
	if got := list(&domain.NotificationScope{Tasks: &domain.TaskScope{}}, 10, ""); !slices.Equal(got, []string{"org"}) {
		t.Fatalf("empty scope list = %v, want [org]", got)
	}

	count := func() int64 {
		t.Helper()
		n, err := r.CountUnreadNotifications(ctx, "u", scope)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if got := count(); got != 4 {
		t.Fatalf("scoped unread = %d, want 4", got)
	}
	for _, id := range []string{"other-task", "other-runner"} {
		if err := r.MarkNotificationRead(ctx, "u", scope, id, at.Add(time.Hour)); !errors.Is(err, core.ErrNotFound) {
			t.Fatalf("marking out-of-scope %s read: %v, want not found", id, err)
		}
		if err := r.MarkNotificationUnread(ctx, "u", scope, id); !errors.Is(err, core.ErrNotFound) {
			t.Fatalf("marking out-of-scope %s unread: %v, want not found", id, err)
		}
	}
	if err := r.MarkAllNotificationsRead(ctx, "u", scope, at.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got := count(); got != 0 {
		t.Fatalf("scoped unread after read-all = %d, want 0", got)
	}
	// Read-all touched only the rows in scope.
	if n, err := r.CountUnreadNotifications(ctx, "u", nil); err != nil || n != 2 {
		t.Fatalf("unscoped unread after scoped read-all = %d, %v; want 2", n, err)
	}
}
