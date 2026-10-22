package retention_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/services/scheduler/retention"
)

type fakeRepo struct {
	insertErr        error
	softDeleteErr    error
	insertCalled     int
	softDeleteCalled int
	softDeleteTaskID string
	softDeleteKeepN  int
	softDeleteAgeMS  int64
	softDeleteNowMS  int64
	insertedExecs    []domain.Execution
	// queue-cap state
	pendingCount  int
	oldestPending domain.Execution
	skipped       []string
	// org override
	orgRetention   domain.OrgRetention
	orgSettingRead int
}

func (r *fakeRepo) GetOrgRetention(context.Context) (domain.OrgRetention, error) {
	r.orgSettingRead++
	return r.orgRetention, nil
}

func (r *fakeRepo) CountPendingByRunnerTask(context.Context, string, string) (int, error) {
	return r.pendingCount, nil
}

func (r *fakeRepo) OldestPendingByRunnerTask(context.Context, string, string) (domain.Execution, error) {
	if r.oldestPending.ID == "" {
		return domain.Execution{}, core.ErrNotFound
	}
	return r.oldestPending, nil
}

func (r *fakeRepo) MarkPendingTerminal(_ context.Context, id string, _ domain.ExecutionStatus, _ domain.EndReason, _, _ time.Time) (int64, error) {
	r.skipped = append(r.skipped, id)
	return 1, nil
}

func (r *fakeRepo) InsertExecutionEvent(_ context.Context, _ domain.ExecutionEvent) error {
	return nil
}

func (r *fakeRepo) InsertServiceExecution(context.Context, domain.Execution) (bool, error) {
	return true, nil
}

func (r *fakeRepo) InsertExecutionPending(ctx context.Context, exec domain.Execution) (domain.Execution, error) {
	r.insertCalled++
	if r.insertErr != nil {
		return domain.Execution{}, r.insertErr
	}
	r.insertedExecs = append(r.insertedExecs, exec)
	return exec, nil
}

func (r *fakeRepo) SoftDeleteByRetention(ctx context.Context, taskID string, keepN int, ageThresholdMS, nowMS int64) error {
	r.softDeleteCalled++
	r.softDeleteTaskID = taskID
	r.softDeleteKeepN = keepN
	r.softDeleteAgeMS = ageThresholdMS
	r.softDeleteNowMS = nowMS
	return r.softDeleteErr
}

func quietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// newInserter builds an Inserter with the station default off, so each test
// pins a task's own retention; newDefaultInserter sets the default.
func newInserter(repo retention.Repo, now time.Time) *retention.Inserter {
	return newDefaultInserter(repo, now, 0)
}

func newDefaultInserter(repo retention.Repo, now time.Time, defaultRuns int) *retention.Inserter {
	return retention.New(repo, "org-test", defaultRuns, nil, timex.NewFakeAt(now), quietLogger())
}

func TestInsert_NoRetention_NoSoftDelete(t *testing.T) {
	repo := &fakeRepo{}
	inserter := newInserter(repo, time.Unix(1700000000, 0))
	exec := domain.Execution{ID: "exec1", TaskID: "task1"}
	task := domain.Task{ID: "task1"}

	got, err := inserter.Insert(context.Background(), exec, task)
	if err != nil {
		t.Fatalf("Insert: %v", err)
	}
	if got.ID != "exec1" {
		t.Fatalf("inserted exec: want exec1, got %q", got.ID)
	}
	if repo.insertCalled != 1 {
		t.Fatalf("insert calls: want 1, got %d", repo.insertCalled)
	}
	if repo.softDeleteCalled != 0 {
		t.Fatalf("soft-delete must not be called when retention is nil; got %d", repo.softDeleteCalled)
	}
}

func TestInsert_RetentionRunsOnly_SoftDeletes(t *testing.T) {
	now := time.UnixMilli(1700000000000)
	repo := &fakeRepo{}
	inserter := newInserter(repo, now)
	exec := domain.Execution{ID: "exec1", TaskID: "task1"}
	task := domain.Task{ID: "task1", RetentionRuns: new(5)}

	if _, err := inserter.Insert(context.Background(), exec, task); err != nil {
		t.Fatalf("Insert: %v", err)
	}
	if repo.softDeleteCalled != 1 {
		t.Fatalf("soft-delete calls: want 1, got %d", repo.softDeleteCalled)
	}
	if repo.softDeleteTaskID != "task1" {
		t.Fatalf("soft-delete taskId: want task1, got %q", repo.softDeleteTaskID)
	}
	if repo.softDeleteKeepN != 5 {
		t.Fatalf("soft-delete keepN: want 5, got %d", repo.softDeleteKeepN)
	}
	if repo.softDeleteAgeMS != 0 {
		t.Fatalf("soft-delete age threshold: want 0 (interval unset), got %d", repo.softDeleteAgeMS)
	}
	if repo.softDeleteNowMS != now.UnixMilli() {
		t.Fatalf("soft-delete now: want %d, got %d", now.UnixMilli(), repo.softDeleteNowMS)
	}
}

func TestInsert_RetentionRunsAndInterval_AgeThresholdComputedFromClock(t *testing.T) {
	now := time.UnixMilli(2000)
	repo := &fakeRepo{}
	inserter := newInserter(repo, now)
	task := domain.Task{
		ID:                "task1",
		RetentionRuns:     new(5),
		RetentionInterval: new(500 * time.Millisecond),
	}
	exec := domain.Execution{ID: "exec1", TaskID: "task1"}

