package notifydelivery

import (
	"context"
	"testing"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
)

func TestKindSeverityFor_NewKinds(t *testing.T) {
	cases := []struct {
		ev      msg.NotificationRaisedEvent
		want    domain.NotificationKind
		wantSev domain.Severity
	}{
		{msg.NotificationRaisedEvent{Kind: string(domain.KindRunQueueFull)}, domain.KindRunQueueFull, domain.SevWarn},
		{msg.NotificationRaisedEvent{Kind: string(domain.KindRunStarted)}, domain.KindRunStarted, domain.SevInfo},
		{msg.NotificationRaisedEvent{Kind: string(domain.KindServiceFatal)}, domain.KindServiceFatal, domain.SevError},
		// A reaped pending execution (crashed/abandoned) never ran: run.missed.
		{msg.NotificationRaisedEvent{Status: "crashed", EndReason: "abandoned"}, domain.KindRunMissed, domain.SevWarn},
		// Any other crash stays run.crashed.
		{msg.NotificationRaisedEvent{Status: "crashed", EndReason: "connection-lost"}, domain.KindRunCrashed, domain.SevError},
		// The daemon's `failures` verdict overrides status-derived severity.
		{msg.NotificationRaisedEvent{Status: "err", IsFailure: new(false)}, domain.KindRunFailed, domain.SevWarn},
		{msg.NotificationRaisedEvent{Status: "timeout", IsFailure: new(true)}, domain.KindRunTimeout, domain.SevError},
		{msg.NotificationRaisedEvent{Status: "stopped", IsFailure: new(false)}, domain.KindRunStopped, domain.SevInfo},
	}
	for _, c := range cases {
		k, s, ok := kindSeverityFor(c.ev)
		if !ok || k != c.want || s != c.wantSev {
			t.Errorf("kindSeverityFor(%+v) = (%s,%s,%v), want (%s,%s,true)", c.ev, k, s, ok, c.want, c.wantSev)
		}
	}
}

// run.started is opt-in: an empty-Kinds route ("everything") must not receive
// it, while every other kind still matches empty-Kinds routes.
func TestMatchRoute_RunStartedIsOptIn(t *testing.T) {
	catchAll := domain.NotificationRoute{Enabled: true}
	explicit := domain.NotificationRoute{Enabled: true, Kinds: []string{string(domain.KindRunStarted)}}
	other := domain.NotificationRoute{Enabled: true, Kinds: []string{string(domain.KindRunFailed)}}

	if matchRoute(catchAll, domain.KindRunStarted, domain.SevInfo, []string{"web"}, "r1") {
		t.Fatal("empty-kinds route received run.started")
	}
	if !matchRoute(explicit, domain.KindRunStarted, domain.SevInfo, []string{"web"}, "r1") {
		t.Fatal("explicit run.started route did not match")
	}
	if matchRoute(other, domain.KindRunStarted, domain.SevInfo, []string{"web"}, "r1") {
		t.Fatal("route for another kind received run.started")
	}
	for _, k := range []domain.NotificationKind{
		domain.KindRunSucceeded, domain.KindRunFailed, domain.KindRunMissed, domain.KindRunQueueFull,
		domain.KindServiceFatal, domain.KindRunnerOffline, domain.KindRunnerOnline,
	} {
		if !matchRoute(catchAll, k, domain.SevError, []string{"web"}, "r1") {
			t.Errorf("empty-kinds route did not match %s", k)
		}
	}
	// Opt-in must also hold end to end through the id matcher.
	ids := matchingNotifierIDs([]domain.NotificationRoute{
		{Enabled: true, NotifierIDs: []string{"all"}},
		{Enabled: true, Kinds: []string{string(domain.KindRunStarted)}, NotifierIDs: []string{"started"}},
	}, domain.KindRunStarted, domain.SevInfo, []string{"web"}, "r1")
	if len(ids) != 1 || ids[0] != "started" {
		t.Fatalf("matching notifiers for run.started = %v, want [started]", ids)
	}
}

func TestHandleRunMissed_FromReapedTerminal(t *testing.T) {
	repo := &fakeRepo{
		routes:    []domain.NotificationRoute{{Enabled: true, NotifierIDs: []string{"inapp1"}}},
		notifiers: []domain.Notifier{{ID: "inapp1", Type: domain.NotifierInApp, Enabled: true}},
	}
	c, _, _ := newTestConsumer(t, repo)
	ev := raised("crashed")
	ev.EndReason = "abandoned"
	if err := c.handle(context.Background(), ev, false, false); err != nil {
		t.Fatal(err)
	}
	if len(repo.inbox) != 1 || repo.inbox[0].Kind != "run.missed" || repo.inbox[0].Severity != "warn" {
		t.Fatalf("inbox = %+v", repo.inbox)
	}
	if repo.inbox[0].Title != "web missed a run" {
		t.Fatalf("title = %q", repo.inbox[0].Title)
	}
}

// Repeated queue-full skips of one task fold into a single inbox row (same
// fingerprint: kind|task|reason) even though each is a distinct event.
func TestHandleQueueFull_CoalescesPerTask(t *testing.T) {
	repo := &fakeRepo{
		routes:    []domain.NotificationRoute{{Enabled: true, NotifierIDs: []string{"inapp1"}}},
		notifiers: []domain.Notifier{{ID: "inapp1", Type: domain.NotifierInApp, Enabled: true}},
	}
	c, _, _ := newTestConsumer(t, repo)
	ctx := context.Background()
	full := func(execID, eventID, task string) msg.NotificationRaisedEvent {
		return msg.NotificationRaisedEvent{
			OrgID: "org1", TaskID: task, TaskName: task, ExecutionID: execID, EventID: eventID,
			Kind: string(domain.KindRunQueueFull), EndReason: "concurrency-limit",
		}
	}
	for i, ev := range []msg.NotificationRaisedEvent{full("x1", "e1", "web"), full("x2", "e2", "web"), full("x3", "e3", "web")} {
		if err := c.handle(ctx, ev, false, false); err != nil {
			t.Fatalf("handle %d: %v", i, err)
		}
	}
	if len(repo.inbox) != 1 || repo.inbox[0].Count != 3 {
		t.Fatalf("same-task queue_full should coalesce to one row with count 3, got %+v", repo.inbox)
	}
	if err := c.handle(ctx, full("x4", "e4", "db"), false, false); err != nil {
		t.Fatal(err)
	}
	if len(repo.inbox) != 2 {
		t.Fatalf("a different task must get its own row, got %d rows", len(repo.inbox))
	}
}

// Task names are unique per runner only: the same-named task failing on two
// runners is two problems and must not fold into one inbox row.
func TestHandleRunFailed_SameNameOnTwoRunnersDoesNotCoalesce(t *testing.T) {
	repo := &fakeRepo{
		routes:    []domain.NotificationRoute{{Enabled: true, NotifierIDs: []string{"inapp1"}}},
		notifiers: []domain.Notifier{{ID: "inapp1", Type: domain.NotifierInApp, Enabled: true}},
	}
	c, _, _ := newTestConsumer(t, repo)
	for i, runner := range []string{"r1", "r2"} {
		ev := msg.NotificationRaisedEvent{
			OrgID: "org1", TaskID: "task-" + runner, TaskName: "backup", RunnerID: runner,
			ExecutionID: "x" + runner, EventID: "x" + runner, Status: "err",
		}
		if err := c.handle(context.Background(), ev, false, false); err != nil {
			t.Fatalf("handle %d: %v", i, err)
		}
	}
	if len(repo.inbox) != 2 {
		t.Fatalf("same name on two runners folded into %d row(s), want 2", len(repo.inbox))
	}
}

// run.started and run.succeeded of the SAME execution are separate events: the
// per-(event, sink) delivery marker must not let the first swallow the second.
func TestHandleStartedThenSucceeded_BothDelivered(t *testing.T) {
	repo := &fakeRepo{
		routes:    []domain.NotificationRoute{{Enabled: true, Kinds: []string{"run.started", "run.succeeded"}, NotifierIDs: []string{"inapp1"}}},
		notifiers: []domain.Notifier{{ID: "inapp1", Type: domain.NotifierInApp, Enabled: true}},
	}
	c, _, _ := newTestConsumer(t, repo)
	ctx := context.Background()

	started := msg.NotificationRaisedEvent{OrgID: "org1", TaskID: "task1", TaskName: "web", ExecutionID: "exec1", EventID: "ev-started", Kind: string(domain.KindRunStarted)}
	if err := c.handle(ctx, started, false, false); err != nil {
		t.Fatal(err)
	}
	if err := c.handle(ctx, raised("ok"), false, false); err != nil {
		t.Fatal(err)
	}
	if len(repo.inbox) != 2 {
		t.Fatalf("inbox rows = %d, want started + succeeded", len(repo.inbox))
	}
}

// A success after a failed run is the task's all-clear: run.recovered reaches
// a rule about failures (not about successes), and the task's failure rows
// are resolved. A success after a success says nothing.
func TestHandleSucceeded_RecoversOnlyAfterAFailure(t *testing.T) {
	repo := &fakeRepo{
		routes:    []domain.NotificationRoute{{Enabled: true, Kinds: []string{"run.failed", "run.recovered"}, NotifierIDs: []string{"inapp1"}}},
		notifiers: []domain.Notifier{{ID: "inapp1", Type: domain.NotifierInApp, Enabled: true}},
	}
	c, _, _ := newTestConsumer(t, repo)
	ctx := context.Background()

	if err := c.handle(ctx, raised("ok"), false, false); err != nil {
		t.Fatal(err)
	}
	if len(repo.inbox) != 0 || len(repo.resolved) != 0 {
		t.Fatalf("a success after a success: inbox %+v, resolved %v", repo.inbox, repo.resolved)
	}

	repo.prevFailed = true
	if err := c.handle(ctx, raised("ok"), false, false); err != nil {
		t.Fatal(err)
	}
	if len(repo.inbox) != 1 || repo.inbox[0].Kind != "run.recovered" || repo.inbox[0].Title != "web recovered" {
		t.Fatalf("inbox = %+v, want one run.recovered", repo.inbox)
	}
	want := "task1||web|run.failed,run.timeout,run.crashed,run.missed"
	if len(repo.resolved) != 1 || repo.resolved[0] != want {
		t.Fatalf("resolved = %v, want [%s]", repo.resolved, want)
	}

	// A redelivery resolves again (idempotent) but adds no second row.
	if err := c.handle(ctx, raised("ok"), true, false); err != nil {
		t.Fatal(err)
	}
	if len(repo.inbox) != 1 {
		t.Fatalf("redelivery added a row: %+v", repo.inbox)
	}
}

// runner.online resolves the runner's offline rows, routed or not.
func TestHandleRunnerOnline_ResolvesOffline(t *testing.T) {
	repo := &fakeRepo{}
	c, _, _ := newTestConsumer(t, repo)
	ev := msg.NotificationRaisedEvent{OrgID: "org1", RunnerID: "r1", EventID: "e1", Kind: string(domain.KindRunnerOnline)}
	if err := c.handle(context.Background(), ev, false, false); err != nil {
		t.Fatal(err)
	}
	if len(repo.resolved) != 1 || repo.resolved[0] != "|r1||runner.offline" {
		t.Fatalf("resolved = %v", repo.resolved)
	}
}
