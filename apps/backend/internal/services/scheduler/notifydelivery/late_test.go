package notifydelivery

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

func lateRun(task, runner, reason string) msg.NotificationRaisedEvent {
	return msg.NotificationRaisedEvent{
		OrgID: "org1", TaskID: task, TaskName: task, ExecutionID: "x-" + task, EventID: "e-" + task,
		RunnerID: runner, Kind: string(domain.KindRunLate), EndReason: reason, Detail: "It was due more than 15m ago.",
	}
}

// Late runs fold per runner and cause: within the usual window behind a busy
// runner, over a day behind an offline one.
func TestHandleRunLate_FoldsPerRunner(t *testing.T) {
	for reason, later := range map[string]int{LateQueued: 2, LateRunnerOffline: 1} {
		clk := timex.NewFakeAt(time.Unix(1700000000, 0))
		repo := &fakeRepo{
			routes: []domain.NotificationRoute{{Enabled: true, NotifierIDs: []string{"inapp1", "hook"}}},
			notifiers: []domain.Notifier{
				{ID: "inapp1", Type: domain.NotifierInApp, Enabled: true},
				{ID: "hook", Type: domain.NotifierWebhook, Enabled: true},
			},
		}
		c, _, del := newTestConsumer(t, repo)
		c.clock, c.dedup = clk, memstate.NewNotifyDedup(clk.Now)
		send := func(evs ...msg.NotificationRaisedEvent) {
			for _, ev := range evs {
				if err := c.handle(context.Background(), ev, false, false); err != nil {
					t.Fatal(err)
				}
			}
		}
		send(lateRun("a", "web-1", reason), lateRun("b", "web-1", reason))
		if len(repo.inbox) == 1 && repo.inbox[0].Body != "It was due more than 15m ago." {
			t.Errorf("%s: body %q repeats the reason its detail words", reason, repo.inbox[0].Body)
		}
		if len(repo.inbox) != 1 || repo.inbox[0].Count != 2 || len(del.calls) != 1 {
			t.Errorf("%s: inbox %+v, %d sent; want one entry and one message", reason, repo.inbox, len(del.calls))
		}
		clk.Advance(3 * time.Hour)
		send(lateRun("c", "web-1", reason))
		if len(repo.inbox) != later || len(del.calls) != later {
			t.Errorf("%s: %d entries, %d sent three hours on, want %d", reason, len(repo.inbox), len(del.calls), later)
		}
		for i := range 11 { // an offline runner's repeats never add up to a second message
			send(lateRun(fmt.Sprint(i), "web-1", reason))
		}
		if sent := map[string]int{LateQueued: 3, LateRunnerOffline: 1}[reason]; len(del.calls) != sent {
			t.Errorf("%s: %d sent after a pile of repeats, want %d", reason, len(del.calls), sent)
		}
		del.calls = del.calls[:later]
		send(lateRun("d", "web-2", reason))
		if len(repo.inbox) != later+1 || len(del.calls) != later+1 {
			t.Errorf("%s: another runner's late run was folded in", reason)
		}
	}
}

// A task whose full queue already alerted doesn't alert again for the run
// waiting in it, except where the first alert didn't go.
func TestHandleRunLate_NotAfterQueueFull(t *testing.T) {
	repo := &fakeRepo{
		routes: []domain.NotificationRoute{
			{Enabled: true, NotifierIDs: []string{"all"}},
			{Enabled: true, Kinds: []string{string(domain.KindRunLate)}, NotifierIDs: []string{"late-only"}},
		},
		notifiers: []domain.Notifier{
			{ID: "all", Type: domain.NotifierWebhook, Enabled: true},
			{ID: "late-only", Type: domain.NotifierWebhook, Enabled: true},
		},
	}
	c, _, del := newTestConsumer(t, repo)
	c.dedup.ClaimSent(QueueFullKey("org1", "a"), time.Hour)
	if err := c.handle(context.Background(), lateRun("a", "web-1", LateQueued), false, false); err != nil {
		t.Fatal(err)
	}
	if len(del.calls) != 1 || del.calls[0].ID != "late-only" {
		t.Errorf("sent to %+v, want late-only", del.calls)
	}
}

func TestRunAlertTitles(t *testing.T) {
	ev := deliveryEvent{TaskName: "backup", RunnerID: "web-1"}
	for kind, want := range map[domain.NotificationKind]string{
		domain.KindRunLate:        "web-1/backup hasn't started",
		domain.KindRunLongRunning: "web-1/backup is still running",
	} {
		ev.Kind = kind
		if got := ev.title(); got != want {
			t.Errorf("%s: %q, want %q", kind, got, want)
		}
	}
}

// A folded entry is titled after the newest late run, so it must open that run
// and not the first one's task.
func TestHandleRunLate_FoldedEntryOpensTheRunItNames(t *testing.T) {
	repo := &fakeRepo{
		routes:    []domain.NotificationRoute{{Enabled: true, NotifierIDs: []string{"inapp1"}}},
		notifiers: []domain.Notifier{{ID: "inapp1", Type: domain.NotifierInApp, Enabled: true}},
	}
	c, _, _ := newTestConsumer(t, repo)
	for _, task := range []string{"backup", "report"} {
		if err := c.handle(context.Background(), lateRun(task, "web-1", LateQueued), false, false); err != nil {
			t.Fatal(err)
		}
	}
	if len(repo.inbox) != 1 || !strings.Contains(repo.inbox[0].Title, "report") {
		t.Fatalf("inbox %+v, want one entry about report", repo.inbox)
	}
	if n := repo.inbox[0]; n.TaskID != "report" || n.ExecutionID != "x-report" {
		t.Errorf("%q opens run %s of task %s, want x-report of report", n.Title, n.ExecutionID, n.TaskID)
	}
}
