package taskmgmt

import (
	"context"
	"slices"
	"testing"

	"github.com/runwisp/station-backend/internal/testutil"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/testutil/pubrec"
)

// TestScheduleChangesBumpWake: schedule mutations bump the wake directly, so
// a dropped best-effort schedule event can't strand the org.
// A concurrency edit rewinds the runner's queued executions and bumps too.
func TestScheduleChangesBumpWake(t *testing.T) {
	repo := newFakeRepoFor()
	wake := memstate.NewWakeIndex()
	svc := New(repo, &pubrec.Publisher{}, wake, memstate.NewConnectionRegistry(memstate.ConnRegistryDeps{}), timex.System(), nil)
	seedRunner(t, repo, "org-1", "r")
	ctx := context.Background()

	created, err := createOne(svc, ctx, "org-1", CreateTaskInput{
		RunnerIDs: []string{"r"}, Name: "n", Kind: domain.KindTask,
		Schedules: &[]ScheduleInput{{Cron: "* * * * *", Timezone: "UTC"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !testutil.Bumped(wake, "org-1") {
		t.Fatal("create did not bump the wake")
	}

	// A no-op edit touches neither the queue nor the wake.
	if _, err := svc.UpdateTask(ctx, "org-1", created.Task.ID, UpdateTaskInput{}); err != nil {
		t.Fatal(err)
	}
	r, _, _ := repo.Open(ctx, "org-1")
	store := r.(*fakeRepo).s
	if testutil.Bumped(wake, "org-1") || len(store.rewound) != 0 {
		t.Fatalf("no-op edit bumped the wake or rewound %v", store.rewound)
	}

	limit := 3
	if _, err := svc.UpdateTask(ctx, "org-1", created.Task.ID, UpdateTaskInput{ConcurrencyLimit: &limit}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(store.rewound, []string{"r"}) || !testutil.Bumped(wake, "org-1") {
		t.Fatalf("concurrency edit: rewound=%v, want a bump too", store.rewound)
	}

	if err := svc.DeleteTask(ctx, "org-1", created.Task.ID); err != nil {
		t.Fatal(err)
	}
	if !testutil.Bumped(wake, "org-1") {
		t.Fatal("delete did not bump the wake")
	}
}
