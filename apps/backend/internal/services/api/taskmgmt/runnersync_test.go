package taskmgmt

import (
	"context"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/eventbus"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/platform/wire"
)

func ask[Rep any](t *testing.T, bus *eventbus.Bus, topic string, req any) Rep {
	t.Helper()
	data, err := wire.Encode(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := bus.Request(context.Background(), topic, data, time.Second)
	if err != nil {
		t.Fatalf("request %s: %v", topic, err)
	}
	var rep Rep
	if err := wire.Decode(raw, &rep); err != nil {
		t.Fatal(err)
	}
	return rep
}

// A daemon's tasks:sync lands over the bus; the hash it carries is what a
// later hello is checked against, so an unchanged catalog isn't resent.
func TestSubscribeRunnerSync(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")
	bus := eventbus.Open(slog.Default())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := svc.SubscribeRunnerSync(ctx, bus, "api", slog.Default()); err != nil {
		t.Fatal(err)
	}
	hash := func(h string) bool {
		return ask[msg.RunnerTasksHashReply](t, bus, msg.TopicReqRunnerTasksHash,
			msg.RunnerTasksHashRequest{OrgID: "org-1", RunnerID: "runner-a", Hash: h}).Known
	}
	if hash("h1") {
		t.Fatal("hash known before any sync")
	}

	rep := ask[msg.RunnerTasksSyncReply](t, bus, msg.TopicReqRunnerTasksSync, msg.RunnerTasksSyncRequest{
		OrgID: "org-1", RunnerID: "runner-a", Hash: "h1",
		Tasks: []msg.RunnerTask{{Name: "a", Kind: "task", Enabled: true, OnOverlap: "kill", RestartPolicy: "on_failure"}},
	})
	if rep.Code != "" || rep.Added != 1 || rep.Total != 1 {
		t.Fatalf("sync reply = %+v", rep)
	}
	if !hash("h1") || hash("h2") {
		t.Fatal("stored hash not reported as known (or another one was)")
	}

	store, _, _ := repo.Open(context.Background(), "org-1")
	tasks, _ := store.(*fakeRepo).ListTasksByRunnerID(context.Background(), "runner-a")
	if len(tasks) != 1 || tasks[0].ConcurrencyBehavior != domain.ConcurrencyBehaviorTerminate ||
		tasks[0].RestartPolicy != domain.RestartOnFailure {
		t.Fatalf("tasks = %+v", tasks)
	}

	// A malformed catalog is final; an unknown runner is not_found.
	if rep := ask[msg.RunnerTasksSyncReply](t, bus, msg.TopicReqRunnerTasksSync, msg.RunnerTasksSyncRequest{
		OrgID: "org-1", RunnerID: "runner-a", Hash: "h3", Tasks: []msg.RunnerTask{{Name: "dup"}, {Name: "dup"}},
	}); rep.Code != "invalid" {
		t.Fatalf("duplicate names: code = %q, want invalid", rep.Code)
	}
	if rep := ask[msg.RunnerTasksSyncReply](t, bus, msg.TopicReqRunnerTasksSync, msg.RunnerTasksSyncRequest{
		OrgID: "org-1", RunnerID: "missing", Hash: "h1",
	}); rep.Code != "not_found" {
		t.Fatalf("unknown runner: code = %q, want not_found", rep.Code)
	}
}

func TestToSyncTaskInputSchedulerKnobs(t *testing.T) {
	jitter, max := 3000, 5
	in := toSyncTaskInput(msg.RunnerTask{Name: "job", Jitter: &jitter, CatchUp: "all", MaxCatchUpRuns: &max, RetryBackoff: "constant"})
	if in.Jitter == nil || *in.Jitter != 3000 || in.CatchUp != domain.MissedRunAll ||
		in.MaxCatchUpRuns == nil || *in.MaxCatchUpRuns != 5 || in.RetryBackoff != nil {
		t.Fatalf("mapped = %+v", in)
	}
}

// blockedRepoFor holds every Open until release closes, after telling entered.
type blockedRepoFor struct {
	*fakeRepoFor
	entered chan struct{}
	release chan struct{}
}

func (b blockedRepoFor) Open(ctx context.Context, orgID string) (Repo, func(), error) {
	b.entered <- struct{}{}
	<-b.release
	return b.fakeRepoFor.Open(ctx, orgID)
}

// Only maxConcurrentSyncs syncs run at once, and one per org; one past either
// is told busy (retryable) at once instead of queueing for the shared org
// pool.
func TestRunnerSyncConcurrencyCapped(t *testing.T) {
	repo := blockedRepoFor{newFakeRepoFor(), make(chan struct{}, maxConcurrentSyncs), make(chan struct{})}
	defer close(repo.release)
	svc := New(repo, &recordingPublisher{}, memstate.NewWakeIndex(), memstate.NewConnectionRegistry(memstate.ConnRegistryDeps{}), timex.System(), nil)
	bus := eventbus.Open(slog.Default())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := svc.SubscribeRunnerSync(ctx, bus, "api", slog.Default()); err != nil {
		t.Fatal(err)
	}
	for i := range maxConcurrentSyncs {
		data, _ := wire.Encode(msg.RunnerTasksSyncRequest{OrgID: fmt.Sprintf("org-%d", i), RunnerID: "runner-a", Hash: "h"})
		go func() { _, _ = bus.Request(ctx, msg.TopicReqRunnerTasksSync, data, 5*time.Second) }()
		<-repo.entered
		if i == 0 {
			// The org's second sync is busy while the station has room.
			if rep := ask[msg.RunnerTasksSyncReply](t, bus, msg.TopicReqRunnerTasksSync, msg.RunnerTasksSyncRequest{
				OrgID: "org-0", RunnerID: "runner-b", Hash: "h",
			}); rep.Code != "busy" {
				t.Fatalf("org's second sync: code = %q, want busy", rep.Code)
			}
		}
	}
	if rep := ask[msg.RunnerTasksSyncReply](t, bus, msg.TopicReqRunnerTasksSync, msg.RunnerTasksSyncRequest{
		OrgID: "org-new", RunnerID: "runner-a", Hash: "h",
	}); rep.Code != "busy" {
		t.Fatalf("sync past the cap: code = %q, want busy", rep.Code)
	}
}
