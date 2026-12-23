package dispatch

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/testutil"
	"github.com/runwisp/station-backend/internal/testutil/pubrec"
)

func TestDecide_FanOut_Happy(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	reg := testutil.LiveRegistry(
		domain.RunnerConnection{ID: "c1"},
		domain.RunnerConnection{ID: "c2"},
		domain.RunnerConnection{ID: "c3"},
	)
	conc := memstate.NewConcurrencyChecker(nil)
	pub := &pubrec.Publisher{}
	dp := &fakeDispatchPublisher{}
	repo := &fakeRepo{}
	d := newDispatcherWithQueue(reg, conc, pub, dp, clk)

	timeout := 1_000
	user := "u1"
	exec := domain.Execution{
		ID:                "x1",
		Priority:          3,
		TriggeredBy:       domain.TriggerCodeManual,
		TriggeredByUserID: &user,
		InputValues:       map[string]string{"k": "v"},
		Script:            []byte(`{"shell":"true"}`),
	}
	task := domain.Task{ID: "t1", Enabled: true, Name: "fan", Timeout: &timeout, Distribution: domain.DistributionFanOut}
	got, err := d.Decide(context.Background(), repo, fakeInserter{repo: repo}, "org1", exec, task, domain.Runner{ID: "r1"}, PostEffectsRepos{})
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if got != DecisionDispatch {
		t.Fatalf("got %v want DecisionDispatch", got)
	}
	// Original + 2 siblings = 3 dispatched rows.
	if len(repo.dispatched) != 3 {
		t.Fatalf("dispatched=%v, want 3", repo.dispatched)
	}
	if len(repo.inserted) != 2 {
		t.Fatalf("inserted siblings=%d, want 2", len(repo.inserted))
	}
	if u := repo.inserted[0].TriggeredByUserID; u == nil || *u != user {
		t.Errorf("sibling TriggeredByUserID = %v, want the parent's", u)
	}
	// Three dispatch publishes, one per connection.
	if len(dp.calls) != 3 {
		t.Fatalf("publish calls=%d, want 3", len(dp.calls))
	}
	conns := map[string]bool{}
	for _, c := range dp.calls {
		conns[c.cmd.ConnectionID] = true
	}
	if !conns["c1"] || !conns["c2"] || !conns["c3"] {
		t.Errorf("missing connection publish: %+v", conns)
	}
	// Three concurrency claims (parent + two siblings).
	if n := held(conc); n != 3 {
		t.Errorf("held=%d, want 3", n)
	}
}

func TestDecide_FanOut_PartialClaimFailure(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	reg := testutil.LiveRegistry(
		domain.RunnerConnection{ID: "c1"},
		domain.RunnerConnection{ID: "c2"},
		domain.RunnerConnection{ID: "c3"},
	)
	// The task's limit of two lets the parent and the first sibling claim;
	// the third claim fails.
	conc := memstate.NewConcurrencyChecker(nil)
	pub := &pubrec.Publisher{}
	dp := &fakeDispatchPublisher{}
	repo := &fakeRepo{}
	d := newDispatcherWithQueue(reg, conc, pub, dp, clk)

	task := domain.Task{ID: "t1", Enabled: true, ConcurrencyLimit: &two, Distribution: domain.DistributionFanOut}
	got, err := d.Decide(context.Background(), repo, fakeInserter{repo: repo}, "org1", domain.Execution{ID: "x1", Script: []byte(`{}`)}, task, domain.Runner{ID: "r1"}, PostEffectsRepos{})
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if got != DecisionDispatch {
		t.Fatalf("got %v want DecisionDispatch", got)
	}
	// Parent + 1 sibling dispatched, third connection skipped on claim fail.
	if len(repo.dispatched) != 2 {
		t.Fatalf("dispatched=%v, want 2", repo.dispatched)
	}
	if len(repo.inserted) != 1 {
		t.Fatalf("inserted siblings=%d, want 1", len(repo.inserted))
	}
}

func TestDecide_FanOut_InsertFailureReleasesSlot(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	reg := testutil.LiveRegistry(
		domain.RunnerConnection{ID: "c1"},
		domain.RunnerConnection{ID: "c2"},
	)
	conc := memstate.NewConcurrencyChecker(nil)
	pub := &pubrec.Publisher{}
	dp := &fakeDispatchPublisher{}
	repo := &fakeRepo{insertErr: errors.New("disk full")}
	d := newDispatcherWithQueue(reg, conc, pub, dp, clk)

	task := domain.Task{ID: "t1", Enabled: true, Distribution: domain.DistributionFanOut}
	if _, err := d.Decide(context.Background(), repo, fakeInserter{repo: repo}, "org1", domain.Execution{ID: "x1", Script: []byte(`{}`)}, task, domain.Runner{ID: "r1"}, PostEffectsRepos{}); err != nil {
		t.Fatalf("Decide: %v", err)
	}
	// Only the parent dispatched.
	if len(repo.dispatched) != 1 {
		t.Errorf("dispatched=%v, want 1", repo.dispatched)
	}
	// Sibling slot was released after insert failure; the parent keeps its.
	if n := held(conc); n != 1 {
		t.Errorf("held=%d, want 1", n)
	}
}

func TestDecide_FanOut_RetryRunsOnce(t *testing.T) {
	clk := timex.NewFakeAt(time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC))
	reg := testutil.LiveRegistry(domain.RunnerConnection{ID: "c1"}, domain.RunnerConnection{ID: "c2"}, domain.RunnerConnection{ID: "c3"})
	repo := &fakeRepo{}
	d := newDispatcherWithQueue(reg, memstate.NewConcurrencyChecker(nil), &pubrec.Publisher{}, &fakeDispatchPublisher{}, clk)

	parent := "x0"
	exec := domain.Execution{ID: "x1", Script: []byte(`{}`), RetryOfExecutionID: &parent, RetryAttempt: 1}
	task := domain.Task{ID: "t1", Enabled: true, Distribution: domain.DistributionFanOut}
	if _, err := d.Decide(context.Background(), repo, fakeInserter{repo: repo}, "org1", exec, task, domain.Runner{ID: "r1"}, PostEffectsRepos{}); err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if len(repo.dispatched) != 1 || len(repo.inserted) != 0 {
		t.Errorf("dispatched=%v inserted=%d, want one dispatch and no siblings", repo.dispatched, len(repo.inserted))
	}
}

func TestDecide_LoadBalanced_DoesNotFanOut(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	reg := testutil.LiveRegistry(
		domain.RunnerConnection{ID: "c1"},
		domain.RunnerConnection{ID: "c2"},
	)
	conc := memstate.NewConcurrencyChecker(nil)
	pub := &pubrec.Publisher{}
	dp := &fakeDispatchPublisher{}
	repo := &fakeRepo{}
	d := newDispatcherWithQueue(reg, conc, pub, dp, clk)

	task := domain.Task{ID: "t1", Enabled: true, Distribution: domain.DistributionLoadBalanced}
	if _, err := d.Decide(context.Background(), repo, fakeInserter{repo: repo}, "org1", domain.Execution{ID: "x1", Script: []byte(`{}`)}, task, domain.Runner{ID: "r1"}, PostEffectsRepos{}); err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if len(repo.dispatched) != 1 {
		t.Errorf("dispatched=%v, want 1", repo.dispatched)
	}
	if len(repo.inserted) != 0 {
		t.Errorf("inserted=%d, want 0", len(repo.inserted))
	}
}

func TestDecide_LoadBalanced_SpreadsOverConnections(t *testing.T) {
	clk := timex.NewFakeAt(time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC))
	reg := testutil.LiveRegistry(domain.RunnerConnection{ID: "c1"}, domain.RunnerConnection{ID: "c2"})
	dp := &fakeDispatchPublisher{}
	d := newDispatcherWithQueue(reg, memstate.NewConcurrencyChecker(nil), &pubrec.Publisher{}, dp, clk)
	task := domain.Task{ID: "t1", Enabled: true, Distribution: domain.DistributionLoadBalanced}
	for i := range 20 {
		repo := &fakeRepo{}
		exec := domain.Execution{ID: fmt.Sprintf("x%d", i), Script: []byte(`{}`)}
		if _, err := d.Decide(context.Background(), repo, fakeInserter{repo: repo}, "org1", exec, task, domain.Runner{ID: "r1"}, PostEffectsRepos{}); err != nil {
			t.Fatalf("Decide: %v", err)
		}
	}
	used := map[string]int{}
	for _, c := range dp.calls {
		used[c.cmd.ConnectionID]++
	}
	if used["c1"] == 0 || used["c2"] == 0 {
		t.Errorf("connections used %v, want runs on both", used)
	}
}

// The re-dispatch goes to the runner's newest connection, the one the hub
// routes to, whatever order the registry lists them in.
func TestRedispatchUnacked_RepublishesToNewestConn(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	reg := testutil.LiveRegistry(
		domain.RunnerConnection{ID: "c-old", ConnectedAt: now.Add(-time.Hour)},
		domain.RunnerConnection{ID: "c-new", ConnectedAt: now.Add(-time.Minute)},
	)
	dp := &fakeDispatchPublisher{}
	repo := &fakeRepo{}
	d := newDispatcherWithQueue(reg, memstate.NewConcurrencyChecker(nil), &pubrec.Publisher{}, dp, clk)

	exec := domain.Execution{ID: "x1", Status: domain.ExecutionStatusDispatched, AckAttempts: 1}
	handled, err := d.RedispatchUnacked(context.Background(), repo, "org1", exec, domain.Task{ID: "t1", Enabled: true}, domain.Runner{ID: "r1"})
	if err != nil {
		t.Fatalf("RedispatchUnacked: %v", err)
	}
	if !handled {
		t.Fatal("expected handled=true")
	}
	if len(repo.redispatched) != 1 || repo.redispatched[0] != "x1" {
		t.Errorf("redispatched=%v", repo.redispatched)
	}
	if got := repo.dispatchedTo["x1"]; got != "c-new" {
		t.Errorf("re-targeted connection=%q want c-new", got)
	}
	if len(dp.calls) != 1 || dp.calls[0].cmd.ConnectionID != "c-new" {
		t.Errorf("dispatch publish=%+v", dp.calls)
	}
}

func TestRedispatchUnacked_NoConnection(t *testing.T) {
	clk := timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	reg := testutil.LiveRegistry() // offline
	repo := &fakeRepo{}
	d := newDispatcher(reg, memstate.NewConcurrencyChecker(nil), &pubrec.Publisher{}, clk)

	handled, err := d.RedispatchUnacked(context.Background(), repo, "org1",
		domain.Execution{ID: "x1", Status: domain.ExecutionStatusDispatched}, domain.Task{ID: "t1", Enabled: true}, domain.Runner{ID: "r1"})
	if err != nil {
		t.Fatalf("RedispatchUnacked: %v", err)
	}
	if handled {
		t.Error("expected handled=false when runner offline")
	}
	if len(repo.redispatched) != 0 {
		t.Errorf("unexpected redispatch: %v", repo.redispatched)
	}
}

func TestRedispatchUnacked_RowMovedOn(t *testing.T) {
	clk := timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	reg := testutil.LiveRegistry(domain.RunnerConnection{ID: "c1"})
	dp := &fakeDispatchPublisher{}
	repo := &fakeRepo{redispatchNoRows: true} // acked/terminalized concurrently
	d := newDispatcherWithQueue(reg, memstate.NewConcurrencyChecker(nil), &pubrec.Publisher{}, dp, clk)

	handled, err := d.RedispatchUnacked(context.Background(), repo, "org1",
		domain.Execution{ID: "x1", Status: domain.ExecutionStatusDispatched}, domain.Task{ID: "t1", Enabled: true}, domain.Runner{ID: "r1"})
	if err != nil {
		t.Fatalf("RedispatchUnacked: %v", err)
	}
	if !handled {
		t.Error("expected handled=true when the row moved on")
	}
	if len(dp.calls) != 0 {
		t.Errorf("must not re-publish after losing the race: %+v", dp.calls)
	}
}

// A row dispatched to one install is re-sent only to that install, even when
// another install of the runner connected later: the other one would run it
// a second time if only the first ack was lost.
func TestRedispatchUnacked_StaysOnItsInstall(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	a, b := "install-a", "install-b"
	reg := testutil.LiveRegistry(
		domain.RunnerConnection{ID: "c-a", Fingerprint: &a, ConnectedAt: now.Add(-time.Hour)},
		domain.RunnerConnection{ID: "c-b", Fingerprint: &b, ConnectedAt: now.Add(-time.Minute)},
	)
	dp := &fakeDispatchPublisher{}
	repo := &fakeRepo{}
	d := newDispatcherWithQueue(reg, memstate.NewConcurrencyChecker(nil), &pubrec.Publisher{}, dp, clk)

	exec := domain.Execution{ID: "x1", Status: domain.ExecutionStatusDispatched, RunnerConnectionFingerprint: &a}
	handled, err := d.RedispatchUnacked(context.Background(), repo, "org1", exec, domain.Task{ID: "t1", Enabled: true}, domain.Runner{ID: "r1"})
	if err != nil || !handled {
		t.Fatalf("RedispatchUnacked: handled=%v err=%v", handled, err)
	}
	if len(dp.calls) != 1 || dp.calls[0].cmd.ConnectionID != "c-a" {
		t.Errorf("dispatch publish=%+v, want c-a", dp.calls)
	}
}

// With its install offline, the row waits (handled=false) instead of going to
// another install.
func TestRedispatchUnacked_InstallOffline(t *testing.T) {
	clk := timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	a, b := "install-a", "install-b"
	reg := testutil.LiveRegistry(domain.RunnerConnection{ID: "c-b", Fingerprint: &b})
	dp := &fakeDispatchPublisher{}
	repo := &fakeRepo{}
	d := newDispatcherWithQueue(reg, memstate.NewConcurrencyChecker(nil), &pubrec.Publisher{}, dp, clk)

	exec := domain.Execution{ID: "x1", Status: domain.ExecutionStatusDispatched, RunnerConnectionFingerprint: &a}
	handled, err := d.RedispatchUnacked(context.Background(), repo, "org1", exec, domain.Task{ID: "t1", Enabled: true}, domain.Runner{ID: "r1"})
	if err != nil || handled {
		t.Fatalf("RedispatchUnacked: handled=%v err=%v, want false", handled, err)
	}
	if len(dp.calls) != 0 || len(repo.redispatched) != 0 {
		t.Errorf("must not re-send to another install: %+v %v", dp.calls, repo.redispatched)
	}
}
