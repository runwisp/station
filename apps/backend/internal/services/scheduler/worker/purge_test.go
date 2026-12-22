package worker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/platform/cron"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/services/scheduler/dispatch"
	"github.com/runwisp/station-backend/internal/testutil"
)

// A claimed org being deleted is purged instead of cycled: a failed purge is
// claimed again after WakeRetry, a successful one leaves the wake index.
func TestPurgeRunsOnTheClaimedCycle(t *testing.T) {
	ctx := t.Context()
	clk := timex.NewFakeAt(time.Unix(1_000_000, 0))
	wake := memstate.NewWakeIndex()
	if err := wake.Bump(ctx, "gone", clk.Now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	var calls int
	purgeErr := errors.New("store down")
	w := New(Deps{
		Wake:  wake,
		Clock: clk,
		PurgeOrg: func(_ context.Context, orgID string) (bool, error) {
			calls++
			return orgID == "gone", purgeErr
		},
	})

	if n := w.tick(ctx); n != 1 || calls != 1 {
		t.Fatalf("first tick claimed %d, purged %d times; want 1, 1", n, calls)
	}
	clk.Advance(WakeRetry - time.Millisecond)
	if n := w.tick(ctx); n != 0 {
		t.Fatalf("a failed purge was claimed again before WakeRetry")
	}
	clk.Advance(time.Millisecond)
	purgeErr = nil
	if n := w.tick(ctx); n != 1 || calls != 2 {
		t.Fatalf("retry tick claimed %d, purged %d times; want 1, 2", n, calls)
	}
	if ids, _, _ := wake.Claim(ctx, math.MaxInt64, 10); len(ids) != 0 {
		t.Errorf("purged org still in the wake index: %v", ids)
	}
}

// A purge too big for one claim yields the worker after purgeSlice and is
// claimed again right away, so other orgs get their cycles in between.
func TestPurgeYieldsAfterItsSlice(t *testing.T) {
	ctx := t.Context()
	defer func(d time.Duration) { purgeSlice = d }(purgeSlice)
	purgeSlice = 10 * time.Millisecond
	clk := timex.NewFakeAt(time.Unix(1_000_000, 0))
	wake := memstate.NewWakeIndex()
	if err := wake.Bump(ctx, "huge", clk.Now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	var calls int
	w := New(Deps{
		Wake:  wake,
		Clock: clk,
		PurgeOrg: func(ctx context.Context, _ string) (bool, error) {
			calls++
			<-ctx.Done() // still deleting when the slice ends
			return true, ctx.Err()
		},
	})
	for want := 1; want <= 2; want++ {
		if n := w.tick(ctx); n != 1 || calls != want {
			t.Fatalf("tick %d claimed %d, purged %d times; want 1, %d", want, n, calls, want)
		}
	}
}

// A purge has the log index check the org once the rows, and their index
// rows with them, are gone.
func TestPurgeKeepsLogIndexInStep(t *testing.T) {
	clk := timex.NewFakeAt(time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC))
	execs := &memExecs{purgedPaths: []string{"org1/2026-01/x0.log.gz"}}
	var checked []string
	w := New(Deps{
		Wake:        memstate.NewWakeIndex(),
		Concurrency: memstate.NewConcurrencyChecker(nil),
		Publisher:   &capturePublisher{},
		Archives:    &testutil.Archives{},
		Repos: &memFactory{bundle: OrgRepos{
			Schedules: &memSchedules{}, Tasks: &memTasks{}, Runners: &memRunners{},
			Executions: execs, Triggers: &memTriggers{}, Inserter: &memInserter{execs: execs},
		}},
		Dispatcher: dispatch.New(dispatch.Deps{
			Registry: testutil.LiveRegistry(), Concurrency: memstate.NewConcurrencyChecker(nil),
			Publisher: fakePublisher{}, Clock: clk, Logger: slog.Default(),
		}),
		Cron:  cron.NewEvaluator(),
		Clock: clk,
		LogIndexCheck: func(orgID string) {
			if len(execs.hardDeleted) == 0 {
				t.Error("log index checked before the rows were deleted")
			}
			checked = append(checked, orgID)
		},
	})
	if _, err := w.processOrg(t.Context(), "org1"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(checked, []string{"org1"}) {
		t.Fatalf("checked %v, want org1 once", checked)
	}
}

// TestProcessOrg_PurgesSoftDeletedArchivesFirst pins the 7-day sweep: the
// listed rows' archives are deleted, then the rows; a failed archive delete
// keeps the rows for the next pass.
func TestProcessOrg_PurgesSoftDeletedArchivesFirst(t *testing.T) {
	for _, failArchives := range []bool{false, true} {
		now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
		clk := timex.NewFakeAt(now)
		execs := &memExecs{purgedPaths: []string{"org1/task1/e1.log.gz", "org1/task1/e2.log.gz"}}
		bundle := OrgRepos{
			Schedules:  &memSchedules{},
			Tasks:      &memTasks{},
			Runners:    &memRunners{},
			Executions: execs,
			Triggers:   &memTriggers{},
			Inserter:   &memInserter{execs: execs},
		}
		archives := &testutil.Archives{}
		if failArchives {
			archives.Err = errors.New("disk gone")
		}
		w := New(Deps{
			Wake:        memstate.NewWakeIndex(),
			Concurrency: memstate.NewConcurrencyChecker(nil),
			Publisher:   &capturePublisher{},
			Archives:    archives,
			Repos:       &memFactory{bundle: bundle},
			Dispatcher: dispatch.New(dispatch.Deps{
				Registry: testutil.LiveRegistry(), Concurrency: memstate.NewConcurrencyChecker(nil),
				Publisher: fakePublisher{}, Clock: clk, Logger: slog.Default(),
			}),
			Cron:   cron.NewEvaluator(),
			Clock:  clk,
			Logger: slog.Default(),
		})
		if _, err := w.processOrg(context.Background(), "org1"); err != nil {
			t.Fatalf("ProcessOrg: %v", err)
		}
		if execs.purgeCalled != 1 || len(archives.Deletes) != 1 || len(archives.Deletes[0]) != 2 {
			t.Fatalf("list calls = %d, archive deletes = %v", execs.purgeCalled, archives.Deletes)
		}
		if want := map[bool]int{false: 2, true: 0}[failArchives]; len(execs.hardDeleted) != want {
			t.Fatalf("failArchives=%v: hard-deleted %v, want %d rows", failArchives, execs.hardDeleted, want)
		}
	}
}

// TestProcessOrg_PurgeSoftDeletedErrorDoesNotFailCycle pins the sweep as
// best-effort: a repo error must WARN-log and let the rest of the cycle
// (and the next wake computation) proceed, not fail processOrg.
func TestProcessOrg_PurgeSoftDeletedErrorDoesNotFailCycle(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	execs := &memExecs{purgeErr: fmt.Errorf("db down")}
	bundle := OrgRepos{
		Schedules:  &memSchedules{},
		Tasks:      &memTasks{},
		Runners:    &memRunners{},
		Executions: execs,
		Triggers:   &memTriggers{},
		Inserter:   &memInserter{execs: execs},
	}
	pub := &capturePublisher{}
	w := New(Deps{
		Wake:        memstate.NewWakeIndex(),
		Concurrency: memstate.NewConcurrencyChecker(nil),
		Publisher:   pub,
		Repos:       &memFactory{bundle: bundle},
		Dispatcher: dispatch.New(dispatch.Deps{
			Registry: testutil.LiveRegistry(), Concurrency: memstate.NewConcurrencyChecker(nil),
			Publisher: fakePublisher{}, Clock: clk, Logger: slog.Default(),
		}),
		Cron:   cron.NewEvaluator(),
		Clock:  clk,
		Logger: slog.Default(),
	})
	next, err := w.processOrg(context.Background(), "org1")
	if err != nil {
		t.Fatalf("ProcessOrg must not fail on sweep error: %v", err)
	}
	if len(pub.topics) != 0 {
		t.Fatalf("must not publish on sweep error, got %v", pub.topics)
	}
	// The unpurged rows' deadline is past; retry at WakeRetry, not MinRewake.
	if want := now.Add(WakeRetry); !next.Equal(want) {
		t.Fatalf("nextWake = %v, want %v", next, want)
	}
}

// TestProcessOrg_PurgeSoftDeletedCappedParksShort pins that a full-batch purge
// (more rows may remain) re-parks the org at WakeRetry: the remaining rows'
// purge deadline is already past, so without it the org would re-wake every
// MinRewake until the backlog drains.
func TestProcessOrg_PurgeSoftDeletedCappedParksShort(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	execs := &memExecs{purgeTotal: MaxExpiredPerCycle}
	bundle := OrgRepos{
		Schedules:  &memSchedules{},
		Tasks:      &memTasks{},
		Runners:    &memRunners{},
		Executions: execs,
		Triggers:   &memTriggers{},
		Inserter:   &memInserter{execs: execs},
	}
	w := New(Deps{
		Wake:        memstate.NewWakeIndex(),
		Concurrency: memstate.NewConcurrencyChecker(nil),
		Publisher:   &capturePublisher{},
		Repos:       &memFactory{bundle: bundle},
		Dispatcher: dispatch.New(dispatch.Deps{
			Registry: testutil.LiveRegistry(), Concurrency: memstate.NewConcurrencyChecker(nil),
			Publisher: fakePublisher{}, Clock: clk, Logger: slog.Default(),
		}),
		Cron:   cron.NewEvaluator(),
		Clock:  clk,
		Logger: slog.Default(),
	})
	next, err := w.processOrg(context.Background(), "org1")
	if err != nil {
		t.Fatalf("processOrg: %v", err)
	}
	if want := now.Add(WakeRetry); !next.Equal(want) {
		t.Fatalf("nextWake = %v, want %v (WakeRetry short-park on capped batch)", next, want)
	}
}

// TestEarliestWake_IdleAndTrash: an org with no deadline parks at the far
// future (no periodic idle pass), and a trashed row pulls the park in to the
// instant its grace lapses so purgeSoftDeleted runs on time.
func TestEarliestWake_IdleAndTrash(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	execs := &memExecs{}
	bundle := OrgRepos{Schedules: &memSchedules{}, Executions: execs}

	got, err := EarliestWake(context.Background(), bundle, now, time.Time{}, nil)
	if err != nil || !got.Equal(now.Add(FarFutureWake)) {
		t.Fatalf("idle: got %v, %v; want %v", got, err, now.Add(FarFutureWake))
	}

	trashed := now.Add(-time.Hour)
	execs.trashedAt = &trashed
	got, err = EarliestWake(context.Background(), bundle, now, time.Time{}, nil)
	if want := trashed.Add(SoftDeleteGrace); err != nil || !got.Equal(want) {
		t.Fatalf("trash: got %v, %v; want %v", got, err, want)
	}
}
