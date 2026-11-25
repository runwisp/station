package notifydelivery

import (
	"context"
	"strings"
	"testing"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
)

func TestKindSeverityFor_ExplicitKinds(t *testing.T) {
	cases := []struct {
		kind    domain.NotificationKind
		wantSev domain.Severity
		wantOK  bool
	}{
		{domain.KindRunnerOffline, domain.SevError, true},
		{domain.KindRunnerOnline, domain.SevInfo, true},
		{"runner.from_the_future", "", false}, // unknown kind from a newer producer: dropped
	}
	for _, c := range cases {
		k, s, ok := kindSeverityFor(msg.NotificationRaisedEvent{Kind: string(c.kind)})
		if k != c.kind || s != c.wantSev || ok != c.wantOK {
			t.Errorf("kindSeverityFor(%s) = (%s,%s,%v), want (%s,%s,%v)", c.kind, k, s, ok, c.kind, c.wantSev, c.wantOK)
		}
	}
}

func runnerEvent(kind domain.NotificationKind, runner, eventID string) msg.NotificationRaisedEvent {
	return msg.NotificationRaisedEvent{
		OrgID: "org1", RunnerID: runner, Kind: string(kind), EventID: eventID,
		Detail: "Runner " + runner + " lost its connection. Last seen 31s ago.",
	}
}

func TestHandleRunnerOffline_InAppRowNamesRunner(t *testing.T) {
	repo := &fakeRepo{
		routes:    []domain.NotificationRoute{{Enabled: true, NotifierIDs: []string{"inapp1"}}},
		notifiers: []domain.Notifier{{ID: "inapp1", Type: domain.NotifierInApp, Enabled: true}},
	}
	c, _, _ := newTestConsumer(t, repo)

	if err := c.handle(context.Background(), runnerEvent(domain.KindRunnerOffline, "box-1", "e1"), false, false); err != nil {
		t.Fatalf("handle: %v", err)
	}
	if len(repo.inbox) != 1 {
		t.Fatalf("inbox rows = %d, want 1", len(repo.inbox))
	}
	row := repo.inbox[0]
	if row.Kind != "runner.offline" || row.Severity != string(domain.SevError) {
		t.Fatalf("row kind/sev = %s/%s", row.Kind, row.Severity)
	}
	if row.Title != "Runner box-1 is offline" || !strings.Contains(row.Body, "Last seen 31s ago") {
		t.Fatalf("title/body = %q / %q", row.Title, row.Body)
	}
	if strings.Contains(row.Body, "Status:") {
		t.Fatalf("runner body must not carry a run Status line: %q", row.Body)
	}
}

// Two runners going offline must not fold into one inbox row, and offline /
// online for one runner must stay separate rows: the fingerprint keys on the
// runner (no task) and the kind.
func TestRunnerEventFingerprintSeparatesRunnersAndKinds(t *testing.T) {
	repo := &fakeRepo{
		routes:    []domain.NotificationRoute{{Enabled: true, NotifierIDs: []string{"inapp1"}}},
		notifiers: []domain.Notifier{{ID: "inapp1", Type: domain.NotifierInApp, Enabled: true}},
	}
	c, _, _ := newTestConsumer(t, repo)
	ctx := context.Background()
	for i, ev := range []msg.NotificationRaisedEvent{
		runnerEvent(domain.KindRunnerOffline, "box-1", "e1"),
		runnerEvent(domain.KindRunnerOffline, "box-2", "e2"),
		runnerEvent(domain.KindRunnerOnline, "box-1", "e3"),
	} {
		if err := c.handle(ctx, ev, false, false); err != nil {
			t.Fatalf("handle %d: %v", i, err)
		}
	}
	if len(repo.inbox) != 3 {
		t.Fatalf("inbox rows = %d, want 3 distinct", len(repo.inbox))
	}
}

// Runner events carry no ExecutionID, so the per-(event, sink) delivery marker
// must key on EventID: a second, different event must not be treated as an
// already-served redelivery of the first.
func TestRunnerEventsUseEventIDForRedeliveryMarker(t *testing.T) {
	repo := &fakeRepo{
		routes:    []domain.NotificationRoute{{Enabled: true, NotifierIDs: []string{"inapp1"}}},
		notifiers: []domain.Notifier{{ID: "inapp1", Type: domain.NotifierInApp, Enabled: true}},
	}
	c, _, _ := newTestConsumer(t, repo)
	ctx := context.Background()

	if err := c.handle(ctx, runnerEvent(domain.KindRunnerOffline, "box-1", "e1"), false, false); err != nil {
		t.Fatal(err)
	}
	// Redelivery of e1: served, no second occurrence.
	if err := c.handle(ctx, runnerEvent(domain.KindRunnerOffline, "box-1", "e1"), true, false); err != nil {
		t.Fatal(err)
	}
	if repo.inbox[0].Count != 1 {
		t.Fatalf("redelivery double-counted: count=%d", repo.inbox[0].Count)
	}
	// A new outage (new EventID) is a real second occurrence.
	if err := c.handle(ctx, runnerEvent(domain.KindRunnerOffline, "box-1", "e2"), false, false); err != nil {
		t.Fatal(err)
	}
	if repo.inbox[0].Count != 2 {
		t.Fatalf("second outage swallowed: count=%d", repo.inbox[0].Count)
	}
}

func TestHandleDropsUnknownExplicitKind(t *testing.T) {
	repo := &fakeRepo{
		routes:    []domain.NotificationRoute{{Enabled: true, NotifierIDs: []string{"inapp1"}}},
		notifiers: []domain.Notifier{{ID: "inapp1", Type: domain.NotifierInApp, Enabled: true}},
	}
	c, _, _ := newTestConsumer(t, repo)
	ev := runnerEvent("runner.from_the_future", "box-1", "e1")
	if err := c.handle(context.Background(), ev, false, false); err != nil {
		t.Fatal(err)
	}
	if len(repo.inbox) != 0 {
		t.Fatalf("unknown kind produced %d rows", len(repo.inbox))
	}
}
