package taskmgmt

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/eventbus"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/platform/wire"
	"github.com/runwisp/station-backend/internal/testutil/pubrec"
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

// blockedRepoFor holds every Open until it takes a value off release, after
// telling entered.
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
// waits for its turn instead of being refused, so a fleet connecting together
// all gets synced.
func TestRunnerSyncConcurrencyCapped(t *testing.T) {
	repo := blockedRepoFor{newFakeRepoFor(), make(chan struct{}, maxConcurrentSyncs+2), make(chan struct{})}
	defer close(repo.release)
	svc := New(repo, &pubrec.Publisher{}, memstate.NewWakeIndex(), memstate.NewConnectionRegistry(memstate.ConnRegistryDeps{}), timex.System(), nil)
	bus := eventbus.Open(slog.Default())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := svc.SubscribeRunnerSync(ctx, bus, "api", slog.Default()); err != nil {
		t.Fatal(err)
	}
	replies := make(chan msg.RunnerTasksSyncReply, maxConcurrentSyncs+2)
	sync := func(org string) {
		data, _ := wire.Encode(msg.RunnerTasksSyncRequest{OrgID: org, RunnerID: "runner-a", Hash: "h"})
		go func() {
			raw, err := bus.Request(ctx, msg.TopicReqRunnerTasksSync, data, 5*time.Second)
			var rep msg.RunnerTasksSyncReply
			if err == nil {
				err = wire.Decode(raw, &rep)
			}
			if err != nil {
				rep.Code = err.Error()
			}
			replies <- rep
		}()
	}
	stillWaiting := func(what string) {
		t.Helper()
		select {
		case <-repo.entered:
			t.Fatalf("%s started past the cap", what)
		case <-time.After(50 * time.Millisecond):
		}
	}

	for i := range maxConcurrentSyncs {
		sync(fmt.Sprintf("org-%d", i))
		<-repo.entered
		if i == 0 {
			sync("org-0") // the org's second sync waits while the station has room
			stillWaiting("org's second sync")
		}
	}
	sync("org-new")
	stillWaiting("a sync past the station-wide cap")

	// Each finished sync lets one waiting sync in, until all six ran (no
	// runner is seeded, so each one that ran answers not_found, never busy).
	for range maxConcurrentSyncs + 2 {
		repo.release <- struct{}{}
		if rep := <-replies; rep.Code != "not_found" {
			t.Fatalf("sync reply = %+v, want it to have run", rep)
		}
	}
}

// Only a failure a retry may clear is the retryable unavailable: the daemon
// holds its run reports until the sync settles.
func TestSyncRefusalCode(t *testing.T) {
	for err, want := range map[error]string{
		fmt.Errorf("x: %w", ErrInvalid):                      "invalid",
		ErrUnknownRunner:                                     "not_found",
		fmt.Errorf("sync: %w", context.DeadlineExceeded):     "unavailable",
		&pgconn.PgError{Code: "40001"}:                       "unavailable",
		fmt.Errorf("tx: %w", &pgconn.PgError{Code: "08006"}): "unavailable",
		&pgconn.PgError{Code: "23505"}:                       "internal",
		errors.New("nil pointer somewhere"):                  "internal",
	} {
		if got := syncRefusalCode(err); got != want {
			t.Errorf("syncRefusalCode(%v) = %q, want %q", err, got, want)
		}
	}
}
