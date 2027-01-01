package orgrepo

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
)

// A resolve reads as read for everyone until the row repeats; a user who
// marks a resolved row unread keeps it unread.
func TestResolveNotificationsReadsForEveryone(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	at := time.UnixMilli(1_700_000_000_000)
	for _, n := range []domain.Notification{
		{ID: "fail", Kind: "run.failed", TaskID: "t1", TaskName: "backup", RunnerID: "r1"},
		{ID: "other", Kind: "run.failed", TaskID: "t2", TaskName: "backup", RunnerID: "r2"},
		{ID: "offline", Kind: "runner.offline", RunnerID: "r1"},
	} {
		n.Fingerprint, n.Severity, n.Title, n.CreatedAt, n.LastOccurredAt = n.ID, "error", n.ID, at, at
		if _, err := r.InsertNotification(ctx, n); err != nil {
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
	resolve := func(taskID, runnerID, kind string, when time.Time) {
		t.Helper()
		if err := r.ResolveNotifications(ctx, taskID, runnerID, "", []string{kind}, when); err != nil {
			t.Fatal(err)
		}
	}

	resolve("t1", "r1", "run.failed", at.Add(time.Minute))
	if got := [2]int64{unread("alice"), unread("bob")}; got != [2]int64{2, 2} {
		t.Fatalf("unread after resolving t1 = %v, want 2 each", got)
	}
	rows, err := r.ListNotifications(ctx, "alice", nil, domain.NotificationFilter{TaskIDs: []string{"t1"}}, 10, "")
	if err != nil || len(rows) != 1 || rows[0].ReadAt == nil || !rows[0].ReadAt.Equal(at.Add(time.Minute)) {
		t.Fatalf("resolved row = %+v, %v; want read at the resolve", rows, err)
	}

	// A repeat re-opens it for everyone; resolving again closes it.
	if _, err := r.CoalesceNotification(ctx, domain.Notification{ID: "fail", LastOccurredAt: at.Add(time.Hour), Title: "fail", TaskID: "t1", TaskName: "backup", RunnerID: "r1"}); err != nil {
		t.Fatal(err)
	}
	if got := unread("alice"); got != 3 {
		t.Fatalf("unread after a repeat = %d, want 3", got)
	}
	resolve("t1", "r1", "run.failed", at.Add(2*time.Hour))
	if err := r.MarkNotificationUnread(ctx, "alice", nil, "fail"); err != nil {
		t.Fatal(err)
	}
	if got := [2]int64{unread("alice"), unread("bob")}; got != [2]int64{3, 2} {
		t.Fatalf("unread after alice marked it unread = %v, want [3 2]", got)
	}

	// A runner's all-clear touches only its own rows without a task.
	resolve("", "r1", "runner.offline", at.Add(time.Hour))
	if got := unread("bob"); got != 1 {
		t.Fatalf("unread after runner r1 is back = %d, want 1 (t2's failure)", got)
	}
}

// PreviousRunFailed looks at the last run before the given one that ended in
// an outcome, passing over stopped and skipped runs.
func TestPreviousRunFailed(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	for i, st := range []string{"err", "stopped", "ok", "timeout", "skip", "ok"} {
		seedExec(t, r, fmt.Sprintf("e%d", i), st, int64(1000+i), nil)
	}
	for id, want := range map[string]bool{"e0": false, "e1": true, "e2": true, "e3": false, "e5": true} {
		got, err := r.PreviousRunFailed(ctx, "t1", id)
		if err != nil || got != want {
			t.Errorf("PreviousRunFailed(%s) = %v, %v; want %v", id, got, err, want)
		}
	}
}
