package orgrepo

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
)

// A muted task matches its own events; a muted runner matches its tasks'
// too. Unmuting is idempotent, and so is muting twice.
func TestNotificationMutes(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	at := time.UnixMilli(1_700_000_000_000)
	muted := func(task, runner string) bool {
		t.Helper()
		m, err := r.IsNotificationMuted(ctx, task, runner)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	set := func(kind, id string, on bool) {
		t.Helper()
		if err := r.SetNotificationMute(ctx, domain.NotificationMute{Kind: kind, TargetID: id}, on, at); err != nil {
			t.Fatal(err)
		}
	}

	set(domain.NotificationMuteTask, "t1", true)
	set(domain.NotificationMuteTask, "t1", true)
	if !muted("t1", "r1") || muted("t2", "r1") || muted("", "") {
		t.Fatal("task mute matched wrong")
	}
	set(domain.NotificationMuteRunner, "r1", true)
	if !muted("t2", "r1") || !muted("", "r1") || muted("t2", "r2") {
		t.Fatal("runner mute matched wrong")
	}
	list, err := r.ListNotificationMutes(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("mutes = %v, %v; want 2", list, err)
	}
	set(domain.NotificationMuteRunner, "r1", false)
	set(domain.NotificationMuteRunner, "r1", false)
	if muted("t2", "r1") {
		t.Fatal("unmuted runner still muted")
	}
}

// The inbox narrows to a task's or a runner's rows.
func TestListNotificationsFilter(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	at := time.UnixMilli(1_700_000_000_000)
	for _, n := range []domain.Notification{
		{ID: "a", TaskID: "t1", RunnerID: "r1"},
		{ID: "b", TaskID: "t2", RunnerID: "r1"},
		{ID: "c", RunnerID: "r2"},
	} {
		n.Fingerprint, n.Kind, n.Severity, n.Title, n.CreatedAt, n.LastOccurredAt = n.ID, "k", "info", n.ID, at, at
		if _, err := r.InsertNotification(ctx, n); err != nil {
			t.Fatal(err)
		}
	}
	ids := func(f domain.NotificationFilter) []string {
		t.Helper()
		rows, err := r.ListNotifications(ctx, "u", nil, f, 10, "")
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, n := range rows {
			out = append(out, n.ID)
		}
		slices.Sort(out)
		return out
	}
	if got := ids(domain.NotificationFilter{TaskIDs: []string{"t1"}}); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("task t1 = %v", got)
	}
	if got := ids(domain.NotificationFilter{TaskIDs: []string{"t1", "t2"}}); !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("tasks t1, t2 = %v", got)
	}
	if got := ids(domain.NotificationFilter{RunnerID: "r1"}); !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("runner r1 = %v", got)
	}
	if got := ids(domain.NotificationFilter{}); len(got) != 3 {
		t.Fatalf("unfiltered = %v", got)
	}
}
