package notifydelivery

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
)

// pagerRig is a consumer with one PagerDuty channel, pd, and one Slack channel
// behind a rule of kinds. Every event it raises is a second after the last.
type pagerRig struct {
	t    *testing.T
	c    *Consumer
	repo *fakeRepo
	del  *fakeDeliverer
	at   int64
}

func newPagerRig(t *testing.T, kinds ...string) *pagerRig {
	repo := &fakeRepo{
		routes: []domain.NotificationRoute{{Enabled: true, Kinds: kinds, NotifierIDs: []string{"pd", "slack"}}},
		notifiers: []domain.Notifier{
			{ID: "pd", Type: domain.NotifierPagerDuty, Enabled: true},
			{ID: "slack", Type: domain.NotifierSlack, Enabled: true},
		},
	}
	c, _, del := newTestConsumer(t, repo)
	return &pagerRig{t: t, c: c, repo: repo, del: del, at: 1700000000}
}

func (r *pagerRig) event(ev msg.NotificationRaisedEvent) msg.NotificationRaisedEvent {
	r.at++
	ev.OrgID, ev.OccurredAt = "org1", time.Unix(r.at, 0).UnixMilli()
	ev.EventID = time.Unix(r.at, 0).String()
	return ev
}

func (r *pagerRig) raise(ev msg.NotificationRaisedEvent) {
	r.t.Helper()
	if err := r.c.handle(context.Background(), r.event(ev), false, false); err != nil {
		r.t.Fatal(err)
	}
}

func (r *pagerRig) runner(kind domain.NotificationKind) {
	r.t.Helper()
	r.raise(msg.NotificationRaisedEvent{RunnerID: "box-1", Kind: string(kind)})
}

// sent returns what channel id got since the last call: "open <incident>",
// "end <incident>".
func (r *pagerRig) sent(id string) []string {
	var out []string
	for i, n := range r.del.calls {
		if n.ID != id {
			continue
		}
		verb := "open "
		if r.del.sent[i].Resolved {
			verb = "end "
		}
		out = append(out, verb+r.del.sent[i].Incident)
	}
	r.del.calls, r.del.sent = nil, nil
	return out
}

func (r *pagerRig) want(step string, want ...string) {
	r.t.Helper()
	if got := r.sent("pd"); !slices.Equal(got, want) {
		r.t.Fatalf("%s: PagerDuty got %q, want %q", step, got, want)
	}
}

// Every failure an all-clear ends has the all-clear's key; nothing else does.
func TestIncidentKeys(t *testing.T) {
	seen := map[string]domain.NotificationKind{}
	for clear, kinds := range resolves {
		of := func(k domain.NotificationKind) string {
			return deliveryEvent{OrgID: "o", Kind: k, TaskID: "t", RunnerID: "r"}.incident()
		}
		key := of(clear)
		for _, k := range kinds {
			if got := of(domain.NotificationKind(k)); got != key {
				t.Errorf("%s has key %q, its all-clear %s %q", k, got, clear, key)
			}
		}
		if other, dup := seen[key]; dup {
			t.Errorf("%s and %s share the key %q", clear, other, key)
		}
		seen[key] = clear
	}

	a := deliveryEvent{OrgID: "o", Kind: domain.KindRunnerOffline, RunnerID: "a"}
	b := a
	b.RunnerID = "b"
	if a.incident() == b.incident() {
		t.Error("two runners share an incident")
	}
	long := deliveryEvent{OrgID: "o", Kind: domain.KindMachineMissed, TaskName: strings.Repeat("x", 253)}
	if n := len(long.incident()); n > maxIncidentKey {
		t.Errorf("key is %d characters", n)
	}
}

// The rule sends only failures: chat hears no all-clear, but the incident ends.
func TestIncidentEndsWithoutARuleForTheAllClear(t *testing.T) {
	r := newPagerRig(t, "run.failed")
	r.raise(msg.NotificationRaisedEvent{TaskID: "t1", TaskName: "web", Status: "err", EndReason: "x"})
	r.want("failed", "open org1/run.failed/t1")

	r.repo.prevFailed = true
	r.raise(msg.NotificationRaisedEvent{TaskID: "t1", TaskName: "web", Status: "ok"})
	if len(r.del.calls) != 1 {
		t.Fatalf("all-clear reached %v, want PagerDuty alone", r.del.calls)
	}
	r.want("recovered", "end org1/run.failed/t1")

	// A rule about other failures opened nothing, so there is nothing to end.
	r = newPagerRig(t, "runner.offline")
	r.repo.prevFailed = true
	r.raise(msg.NotificationRaisedEvent{TaskID: "t1", TaskName: "web", Status: "ok"})
	r.want("not this rule's")
}

// Successes and other news aren't incidents, whatever the rule says.
func TestIncidentOnlyForProblems(t *testing.T) {
	r := newPagerRig(t)
	r.raise(msg.NotificationRaisedEvent{TaskID: "t1", TaskName: "web", Status: "ok"})
	r.raise(msg.NotificationRaisedEvent{TaskID: "t1", TaskName: "web", Status: "stopped"})
	if len(r.del.calls) != 2 {
		t.Fatalf("Slack got %d, want both", len(r.del.calls))
	}
	r.want("news")
	r.raise(msg.NotificationRaisedEvent{TaskID: "t1", TaskName: "web", Kind: string(domain.KindRunQueueFull)})
	r.want("a warning", "open org1/run.queue_full/t1")
}

// Repeats fold, but a failure after an all-clear is a new incident even
// within the window, and no all-clear is ever held back.
func TestIncidentRepeats(t *testing.T) {
	r := newPagerRig(t)
	key := deliveryEvent{OrgID: "org1", Kind: domain.KindRunnerOffline, RunnerID: "box-1"}.incident()
	r.runner(domain.KindRunnerOffline)
	r.runner(domain.KindRunnerOffline)
	r.want("the repeat is suppressed", "open "+key)
	for range 3 {
		r.runner(domain.KindRunnerOnline)
		r.runner(domain.KindRunnerOffline)
		r.want("flapping", "end "+key, "open "+key)
	}
}

// A retry that was overtaken by the opposite event must not undo it.
func TestIncidentRetryOvertaken(t *testing.T) {
	ctx := context.Background()
	offline := msg.NotificationRaisedEvent{RunnerID: "box-1", Kind: string(domain.KindRunnerOffline)}
	online := msg.NotificationRaisedEvent{RunnerID: "box-1", Kind: string(domain.KindRunnerOnline)}
	key := deliveryEvent{OrgID: "org1", Kind: domain.KindRunnerOffline, RunnerID: "box-1"}.incident()
	for name, tc := range map[string]struct {
		first, second msg.NotificationRaisedEvent
		want          string
	}{
		"failure after its all-clear":  {offline, online, "end " + key},
		"all-clear after a new outage": {online, offline, "open " + key},
	} {
		t.Run(name, func(t *testing.T) {
			r := newPagerRig(t)
			r.repo.routes[0].NotifierIDs = []string{"pd"}
			first := r.event(tc.first)
			r.del.failN = 1
			if err := r.c.handle(ctx, first, false, false); err == nil {
				t.Fatal("want the first send to fail")
			}
			r.raise(tc.second)
			if err := r.c.handle(ctx, first, true, false); err != nil {
				t.Fatal(err)
			}
			r.want("after the retry", tc.want)
		})
	}

	// Not overtaken: the retry sends, also past a suppressed repeat.
	r := newPagerRig(t)
	r.repo.routes[0].NotifierIDs = []string{"pd"}
	first := r.event(offline)
	r.del.failN = 1
	_ = r.c.handle(ctx, first, false, false)
	r.raise(offline)
	r.want("the repeat is suppressed")
	if err := r.c.handle(ctx, first, true, false); err != nil {
		t.Fatal(err)
	}
	r.want("the retry", "open "+key)
}

// A quiet all-clear ends the incident and tells nobody else.
func TestIncidentQuietAllClear(t *testing.T) {
	r := newPagerRig(t)
	r.raise(msg.NotificationRaisedEvent{TaskName: "backup", Kind: string(domain.KindCheckInMissed)})
	key := "org1/checkin.failed/backup"
	r.want("missed", "open "+key)
	r.raise(msg.NotificationRaisedEvent{TaskName: "backup", Kind: string(domain.KindCheckInRecovered), Quiet: true})
	if len(r.del.calls) != 1 || len(r.repo.resolved) != 0 {
		t.Fatalf("quiet all-clear reached %v and resolved %v", r.del.calls, r.repo.resolved)
	}
	r.want("the machine's alert took over", "end "+key)
}

func TestIncidentLateRunsArePerRunner(t *testing.T) {
	r := newPagerRig(t, string(domain.KindRunLate))
	r.raise(lateRun("a", "web-1", LateQueued))
	r.raise(lateRun("b", "web-1", LateQueued))
	if got := r.sent("pd"); len(got) != 1 {
		t.Fatalf("PagerDuty got %q, want one incident per runner", got)
	}
}
