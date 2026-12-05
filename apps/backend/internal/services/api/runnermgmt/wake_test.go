package runnermgmt

import (
	"context"
	"slices"
	"testing"

	"github.com/runwisp/station-backend/internal/testutil"

	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

// TestUpdateRunnerConcurrencyRewindsQueue: raising the runner's limit must
// hand queued executions a fresh decision now, not after the scheduler's
// queue fallback. Other edits leave the queue alone; enabling the runner
// wakes the org.
func TestUpdateRunnerConcurrencyRewindsQueue(t *testing.T) {
	repo := newFakeRepoFor()
	wake := memstate.NewWakeIndex()
	svc := keyed(New(repo, nil, nil, nil, nil, wake, timex.System()))
	ctx := context.Background()
	if _, err := svc.CreateRunner(ctx, "org-1", CreateRunnerInput{ID: "r"}); err != nil {
		t.Fatal(err)
	}
	r, _, _ := repo.Open(ctx, "org-1")
	store := r.(*fakeRepo).s

	disabled := false
	if _, err := svc.UpdateRunner(ctx, "org-1", "r", UpdateRunnerInput{Enabled: &disabled}); err != nil {
		t.Fatal(err)
	}
	if len(store.rewound) != 0 || testutil.Bumped(wake, "org-1") {
		t.Fatalf("enabled edit: rewound=%v, or bumped the wake", store.rewound)
	}

	limit := 4
	if _, err := svc.UpdateRunner(ctx, "org-1", "r", UpdateRunnerInput{ConcurrencyLimit: &limit}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(store.rewound, []string{"r"}) || !testutil.Bumped(wake, "org-1") {
		t.Fatalf("limit edit: rewound=%v, want a bump too", store.rewound)
	}

	// Enabling a paused runner wakes the org so its pending runs dispatch.
	enabled := true
	if _, err := svc.UpdateRunner(ctx, "org-1", "r", UpdateRunnerInput{Enabled: &enabled}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(store.rewound, []string{"r"}) || !testutil.Bumped(wake, "org-1") {
		t.Fatalf("enable: rewound=%v, want a bump too", store.rewound)
	}
}
