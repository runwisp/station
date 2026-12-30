package notifydelivery

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

func TestKindSeverityFor(t *testing.T) {
	cases := []struct {
		status   domain.ExecutionStatus
		wantKind domain.NotificationKind
		wantSev  domain.Severity
		wantOK   bool
	}{
		{domain.ExecutionStatusOK, domain.KindRunSucceeded, domain.SevInfo, true},
		{domain.ExecutionStatusErr, domain.KindRunFailed, domain.SevError, true},
		{domain.ExecutionStatusTimeout, domain.KindRunTimeout, domain.SevWarn, true},
		{domain.ExecutionStatusCrashed, domain.KindRunCrashed, domain.SevError, true},
		{domain.ExecutionStatusStopped, domain.KindRunStopped, domain.SevInfo, true},
		{domain.ExecutionStatusRunning, "", "", false},
	}
	for _, c := range cases {
		k, s, ok := kindSeverityFor(msg.NotificationRaisedEvent{Status: string(c.status)})
		if k != c.wantKind || s != c.wantSev || ok != c.wantOK {
			t.Errorf("kindSeverityFor(%s) = (%s,%s,%v), want (%s,%s,%v)",
				c.status, k, s, ok, c.wantKind, c.wantSev, c.wantOK)
		}
	}
}

func TestMatchRoute(t *testing.T) {
	base := domain.NotificationRoute{Enabled: true}
	failKind := domain.KindRunFailed

	t.Run("disabled never matches", func(t *testing.T) {
		r := base
		r.Enabled = false
		if matchRoute(r, failKind, domain.SevError, []string{"web"}, "r1") {
			t.Fatal("disabled route matched")
		}
	})
	t.Run("kind filter", func(t *testing.T) {
		r := base
		r.Kinds = []string{string(domain.KindRunSucceeded)}
		if matchRoute(r, failKind, domain.SevError, []string{"web"}, "r1") {
			t.Fatal("kind mismatch matched")
		}
		r.Kinds = []string{string(failKind)}
		if !matchRoute(r, failKind, domain.SevError, []string{"web"}, "r1") {
			t.Fatal("kind match did not match")
		}
	})
	t.Run("min severity", func(t *testing.T) {
		r := base
		r.MinSeverity = string(domain.SevError)
		if matchRoute(r, domain.KindRunTimeout, domain.SevWarn, []string{"web"}, "r1") {
			t.Fatal("below min severity matched")
		}
		if !matchRoute(r, failKind, domain.SevError, []string{"web"}, "r1") {
			t.Fatal("at min severity did not match")
		}
	})
	t.Run("task glob", func(t *testing.T) {
		r := base
		r.TaskGlob = "web-*"
		if matchRoute(r, failKind, domain.SevError, []string{"db-backup"}, "r1") {
			t.Fatal("glob mismatch matched")
		}
		if !matchRoute(r, failKind, domain.SevError, []string{"web-api"}, "r1") {
			t.Fatal("glob match did not match")
		}
		r.TaskGlob = "db-*, web-*"
		if !matchRoute(r, failKind, domain.SevError, []string{"web-api"}, "r1") {
			t.Fatal("second of two globs did not match")
		}
		if matchRoute(r, failKind, domain.SevError, []string{"cron"}, "r1") {
			t.Fatal("neither glob should match")
		}
		for glob, want := range map[string]bool{"*": true, "billing*": true, "billing/*": true, "billing?nightly": true, "web*": false} {
			r.TaskGlob = glob
			if got := matchRoute(r, failKind, domain.SevError, []string{"billing/nightly"}, "r1"); got != want {
				t.Errorf("%q on billing/nightly = %v, want %v", glob, got, want)
			}
		}
	})
	t.Run("runner", func(t *testing.T) {
		r := base
		r.RunnerIDs = []string{"r0", "r1"}
		if matchRoute(r, failKind, domain.SevError, []string{"web"}, "r2") {
			t.Fatal("another runner's event matched")
		}
		if !matchRoute(r, domain.KindRunnerOffline, domain.SevError, []string{""}, "r1") {
			t.Fatal("the runner's own event did not match")
		}
	})
}

func TestMatchingNotifierIDsDedupesOrdered(t *testing.T) {
	routes := []domain.NotificationRoute{
		{Enabled: true, NotifierIDs: []string{"a", "b"}},
		{Enabled: false, NotifierIDs: []string{"c"}},     // disabled: skipped
		{Enabled: true, NotifierIDs: []string{"b", "d"}}, // b is a dup
	}
	got := matchingNotifierIDs(routes, domain.KindRunFailed, domain.SevError, []string{"x"}, "r1")
	want := []string{"a", "b", "d"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

func TestRenderFingerprintTitleLink(t *testing.T) {
	ec := 2
	de := deliveryEvent{
		OrgID:       "org1",
		Kind:        domain.KindRunFailed,
		Severity:    domain.SevError,
		TaskID:      "task1",
		TaskName:    "web",
		ExecutionID: "exec1",
		RunnerID:    "web-prod-1",
		Status:      "err",
		EndReason:   "crashed",
		ExitCode:    &ec,
		OccurredAt:  time.Unix(1700000000, 0),
	}
	if fp := de.fingerprint(); fp != "run.failed|task1|crashed" {
		t.Errorf("fingerprint = %q", fp)
	}
	m := de.render(3, "https://dash.example.com/")
	if m.Title != "web-prod-1/web failed" {
		t.Errorf("title = %q", m.Title)
	}
	if want := "https://dash.example.com/tasks/task1/runs/exec1?org=org1"; de.executionLink("https://dash.example.com/") != want {
		t.Errorf("link = %q", de.executionLink("https://dash.example.com/"))
	}
	for _, sub := range []string{"Exit code 2 · crashed", "Tue 14 Nov 2023, 22:13:20 UTC", "Happened 3 times", "View run: https://dash.example.com/tasks/task1/runs/exec1?org=org1"} {
		if !strings.Contains(m.Body(), sub) {
			t.Errorf("body missing %q:\n%s", sub, m.Body())
		}
	}
}

func TestDecideOutboundCoalescing(t *testing.T) {
	clk := timex.NewFakeAt(time.Unix(1700000000, 0))
	c := &Consumer{dedup: memstate.NewNotifyDedup(clk.Now), window: time.Minute, everyN: 3}
	deliver := func() (bool, int) {
		de := deliveryEvent{OrgID: "org1", Kind: domain.KindRunFailed, TaskID: "t"}
		d := c.decideOutbound("n1", de.fingerprint(), de)
		return d.deliver, d.count
	}

	// 1st delivers (count 1); 2nd suppressed; 3rd delivers (count 3).
	if ok, n := deliver(); !ok || n != 1 {
		t.Fatalf("hit 1 = (%v,%d), want (true,1)", ok, n)
	}
	if ok, _ := deliver(); ok {
		t.Fatal("hit 2 delivered, want suppressed")
	}
	if ok, n := deliver(); !ok || n != 3 {
		t.Fatalf("hit 3 = (%v,%d), want (true,3)", ok, n)
	}

	// Window expiry resets the counter → next hit delivers as a fresh first.
	clk.Advance(2 * time.Minute)
	if ok, n := deliver(); !ok || n != 1 {
		t.Fatalf("post-expiry = (%v,%d), want (true,1)", ok, n)
	}
}

func TestHandleInAppInsertAndInboxEvent(t *testing.T) {
	repo := &fakeRepo{
		routes:    []domain.NotificationRoute{{Enabled: true, NotifierIDs: []string{"inapp1"}}},
		notifiers: []domain.Notifier{{ID: "inapp1", Type: domain.NotifierInApp, Enabled: true}},
	}
	c, pub, _ := newTestConsumer(t, repo)

	in := raised("err")
	in.RunnerID = "box-1"
	if err := c.handle(context.Background(), in, false, false); err != nil {
		t.Fatalf("handle: %v", err)
	}
	if len(repo.inbox) != 1 {
		t.Fatalf("inbox rows = %d, want 1", len(repo.inbox))
	}
	if len(repo.outcomes) != 1 || repo.outcomes[0] != nil {
		t.Fatalf("delivery outcomes = %v, want one success", repo.outcomes)
	}
	row := repo.inbox[0]
	if row.Kind != string(domain.KindRunFailed) || row.Count != 1 || row.TaskName != "web" || row.RunnerID != "box-1" {
		t.Fatalf("row = %+v", row)
	}
	if len(pub.Events()) != 1 || pub.Events()[0].Topic != msg.TopicNotificationInbox("org1") {
		t.Fatalf("published = %+v", pub.Events())
	}
	ev, ok := pub.Events()[0].Payload.(msg.NotificationInboxEvent)
	if !ok || ev.Count != 1 || ev.RunnerID != "box-1" {
		t.Fatalf("inbox event = %+v (ok=%v)", pub.Events()[0].Payload, ok)
	}
}

// A muted task or runner raises nothing, the inbox included.
func TestHandleSkipsMutedTaskAndRunner(t *testing.T) {
	for _, id := range []string{"task1", "box-1"} {
		repo := &fakeRepo{
			routes:    []domain.NotificationRoute{{Enabled: true, NotifierIDs: []string{"inapp1"}}},
			notifiers: []domain.Notifier{{ID: "inapp1", Type: domain.NotifierInApp, Enabled: true}},
			muted:     map[string]bool{id: true},
		}
		c, _, _ := newTestConsumer(t, repo)
		in := raised("err")
		in.TaskID, in.RunnerID = "task1", "box-1"
		if err := c.handle(context.Background(), in, false, false); err != nil {
			t.Fatalf("%s: handle: %v", id, err)
		}
		if len(repo.inbox) != 0 {
			t.Fatalf("%s muted: inbox rows = %d, want 0", id, len(repo.inbox))
		}
	}
}

func TestHandleInAppCoalescesWithinWindow(t *testing.T) {
	repo := &fakeRepo{
		routes:    []domain.NotificationRoute{{Enabled: true, NotifierIDs: []string{"inapp1"}}},
		notifiers: []domain.Notifier{{ID: "inapp1", Type: domain.NotifierInApp, Enabled: true}},
	}
	c, _, _ := newTestConsumer(t, repo)
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		ev := raised("err")
		ev.EventID = fmt.Sprint("exec", i) // three runs failing, not one redelivered
		if err := c.handle(ctx, ev, false, false); err != nil {
			t.Fatalf("handle %d: %v", i, err)
		}
	}
	if len(repo.inbox) != 1 {
		t.Fatalf("inbox rows = %d, want 1 (coalesced)", len(repo.inbox))
	}
	if repo.inbox[0].Count != 3 {
		t.Fatalf("count = %d, want 3", repo.inbox[0].Count)
	}
}

func TestHandleDropsUnmappedStatusAndUnroutedKind(t *testing.T) {
	repo := &fakeRepo{
		routes:    []domain.NotificationRoute{{Enabled: true, Kinds: []string{string(domain.KindRunFailed)}, NotifierIDs: []string{"inapp1"}}},
		notifiers: []domain.Notifier{{ID: "inapp1", Type: domain.NotifierInApp, Enabled: true}},
	}
	c, _, _ := newTestConsumer(t, repo)
	ctx := context.Background()

	// Non-terminal status → dropped before any repo work.
	if err := c.handle(ctx, raised("running"), false, false); err != nil {
		t.Fatalf("handle running: %v", err)
	}
	// Terminal but route only fires on failure → success produces no row.
	if err := c.handle(ctx, raised("ok"), false, false); err != nil {
		t.Fatalf("handle ok: %v", err)
	}
	if len(repo.inbox) != 0 {
		t.Fatalf("inbox rows = %d, want 0", len(repo.inbox))
	}
}

// On a transient send failure the handler returns an error (→ Nak); the
// redelivery force-sends the still-unserved sink WITHOUT a second count (which
// would advance the every-N gate), then a further redelivery is a no-op because
// the sink is now marked served.
func TestRedeliveryRetriesFailedOutboundOnceWithoutRecount(t *testing.T) {
	dedup := memstate.NewNotifyDedup(nil)
	del := &fakeDeliverer{failN: 1} // first send fails
	c := newOutboundConsumer(t, dedup, del)
	ctx := context.Background()
	ev := raised("err")
	coalKey := notifyCoalesceKey("org1", "slack1|"+deliveryEvent{Kind: domain.KindRunFailed, TaskID: "task1", TaskName: "web"}.fingerprint())

	// First delivery: gate counts to 1 and tries to send → send fails → Nak.
	if err := c.handle(ctx, ev, false, false); err == nil {
		t.Fatal("first delivery: want error (send failed), got nil")
	}
	if len(del.calls) != 0 {
		t.Fatalf("delivered %d, want 0 (first send failed)", len(del.calls))
	}

	// Redelivery: force-send the unserved sink, no recount; succeeds + marks sent.
	if err := c.handle(ctx, ev, true, false); err != nil {
		t.Fatalf("redelivery: %v", err)
	}
	if len(del.calls) != 1 {
		t.Fatalf("delivered %d, want 1", len(del.calls))
	}

	// Further redelivery: sink already served → no-op.
	if err := c.handle(ctx, ev, true, false); err != nil {
		t.Fatalf("second redelivery: %v", err)
	}
	if len(del.calls) != 1 {
		t.Fatalf("delivered %d, want 1 (served sink not re-sent)", len(del.calls))
	}
	// The one count so far, plus this one.
	if n := dedup.Coalesce(coalKey, time.Minute); n != 2 {
		t.Fatalf("coalesce count = %d, want 1 (no recount on redelivery)", n-1)
	}
}

// A repeat suppressed by the coalescing gate on its first delivery is marked
// served, so a later redelivery does NOT mistake it for a failed send and
// force-deliver it (which would be spam).
func TestSuppressedRepeatNotForceDeliveredOnRedelivery(t *testing.T) {
	dedup := memstate.NewNotifyDedup(nil)
	del := &fakeDeliverer{}
	c := newOutboundConsumer(t, dedup, del)
	ctx := context.Background()
	fp := deliveryEvent{Kind: domain.KindRunFailed, TaskID: "task1", TaskName: "web"}.fingerprint()
	coalKey := notifyCoalesceKey("org1", "slack1|"+fp)
	dedup.Coalesce(coalKey, time.Minute) // a prior execution already delivered as the first hit

	// This execution's first delivery: gate counts to 2 → suppressed (everyN=3).
	if err := c.handle(ctx, raised("err"), false, false); err != nil {
		t.Fatalf("first delivery: %v", err)
	}
	if len(del.calls) != 0 {
		t.Fatalf("delivered %d, want 0 (suppressed)", len(del.calls))
	}

	// Redelivery must not force-send the suppressed repeat.
	if err := c.handle(ctx, raised("err"), true, false); err != nil {
		t.Fatalf("redelivery: %v", err)
	}
	if len(del.calls) != 0 {
		t.Fatalf("delivered %d, want 0 (suppressed repeat not force-delivered)", len(del.calls))
	}
	if n := dedup.Coalesce(coalKey, time.Minute); n != 3 {
		t.Fatalf("coalesce count = %d, want 2 (no recount on redelivery)", n-1)
	}
}

// An outbound sink that keeps failing is Nak'd (error) on every delivery until
// the final one, where it is surfaced as a delivery-failed in-app row and Acked
// (nil) so the queue stops looping. Driven through Handle so the NumDelivered →
// finalAttempt threshold (MaxDeliver) is exercised end to end.
func TestFinalAttemptSurfacesDeliveryFailure(t *testing.T) {
	repo := &fakeRepo{
		routes:    []domain.NotificationRoute{{Enabled: true, NotifierIDs: []string{"hook1"}}},
		notifiers: []domain.Notifier{{ID: "hook1", Type: domain.NotifierWebhook, Enabled: true, DisplayName: "Ops Hook"}},
	}
	del := &fakeDeliverer{failN: 100} // every send fails
	c := New(Deps{
		Repos:      fakeRepoFor{repo},
		Dedup:      memstate.NewNotifyDedup(nil),
		Deliverer:  del,
		Clock:      timex.NewFakeAt(time.Unix(1700000000, 0)),
		Window:     time.Minute,
		EveryN:     10,
		MaxDeliver: 3,
	})
	ids := 0
	c.idFunc = func() string { ids++; return "id" + string(rune('0'+ids)) }
	ctx := context.Background()
	data, err := marshalRaised(raised("err"))
	if err != nil {
		t.Fatal(err)
	}

	// Deliveries 1 and 2: send fails, not yet final → Nak (error), no inbox row.
	for d := 1; d <= 2; d++ {
		if err := c.Handle(ctx, core.InboundMessage{Data: data, NumDelivered: d}); err == nil {
			t.Fatalf("delivery %d: want error (Nak), got nil", d)
		}
		if len(repo.inbox) != 0 {
			t.Fatalf("delivery %d: inbox rows = %d, want 0", d, len(repo.inbox))
		}
	}

	// Delivery 3 == MaxDeliver: still fails, but now surfaced + Acked (nil).
	if err := c.Handle(ctx, core.InboundMessage{Data: data, NumDelivered: 3}); err != nil {
		t.Fatalf("final delivery: want nil (Ack), got %v", err)
	}
	if len(repo.inbox) != 1 {
		t.Fatalf("inbox rows = %d, want 1 (delivery-failed surfaced)", len(repo.inbox))
	}
	row := repo.inbox[0]
	if row.Kind != string(domain.KindNotifyDeliveryFailed) || row.Severity != string(domain.SevError) {
		t.Fatalf("row kind/severity = %q/%q, want %q/error", row.Kind, row.Severity, domain.KindNotifyDeliveryFailed)
	}
	if !strings.Contains(row.Body, "Ops Hook") || !strings.Contains(row.Body, "send failed") {
		t.Fatalf("row body missing notifier label or cause: %q", row.Body)
	}
	if len(del.calls) != 0 {
		t.Fatalf("delivered %d, want 0 (all sends failed)", len(del.calls))
	}
	// Only the final failure is recorded on the channel; retries are not.
	if len(repo.outcomes) != 1 || repo.outcomes[0] == nil {
		t.Fatalf("recorded outcomes = %v, want one failure", repo.outcomes)
	}
}

// A redelivery does not re-write the in-app inbox once the in-app sink is
// marked served, so the occurrence count is not inflated.
func TestRedeliverySkipsServedInApp(t *testing.T) {
	repo := &fakeRepo{
		routes:    []domain.NotificationRoute{{Enabled: true, NotifierIDs: []string{"inapp1"}}},
		notifiers: []domain.Notifier{{ID: "inapp1", Type: domain.NotifierInApp, Enabled: true}},
	}
	c, _, _ := newTestConsumer(t, repo)
	ctx := context.Background()

	if err := c.handle(ctx, raised("err"), false, false); err != nil {
		t.Fatalf("first delivery: %v", err)
	}
	if err := c.handle(ctx, raised("err"), true, false); err != nil {
		t.Fatalf("redelivery: %v", err)
	}
	if len(repo.inbox) != 1 {
		t.Fatalf("inbox rows = %d, want 1", len(repo.inbox))
	}
	if repo.inbox[0].Count != 1 {
		t.Fatalf("count = %d, want 1 (redelivery not double-counted)", repo.inbox[0].Count)
	}
}
