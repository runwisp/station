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
)

func TestDecide_FanOut_Happy(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	reg := liveRegistry(
		domain.RunnerConnection{ID: "c1"},
		domain.RunnerConnection{ID: "c2"},
		domain.RunnerConnection{ID: "c3"},
	)
	conc := memstate.NewConcurrencyChecker(nil)
	pub := &fakePublisher{}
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
	reg := liveRegistry(
		domain.RunnerConnection{ID: "c1"},
		domain.RunnerConnection{ID: "c2"},
		domain.RunnerConnection{ID: "c3"},
	)
	// The task's limit of two lets the parent and the first sibling claim;
	// the third claim fails.
	conc := memstate.NewConcurrencyChecker(nil)
	pub := &fakePublisher{}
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
	reg := liveRegistry(
		domain.RunnerConnection{ID: "c1"},
		domain.RunnerConnection{ID: "c2"},
	)
	conc := memstate.NewConcurrencyChecker(nil)
	pub := &fakePublisher{}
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

