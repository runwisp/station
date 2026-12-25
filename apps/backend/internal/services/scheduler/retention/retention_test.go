package retention_test

import (
	"context"
	"errors"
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
	counts        domain.QueueCounts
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

func (r *fakeRepo) QueueCounts(context.Context, string, string) (domain.QueueCounts, error) {
	counts := r.counts
	counts.Waiting = r.pendingCount
	return counts, nil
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

// offline is a runner that can't take anything: every pending run waits.
func offline(string, string) bool { return false }

// newInserter builds an Inserter with the station default off, so each test
// pins a task's own retention; newDefaultInserter sets the default.
func newInserter(repo retention.Repo, now time.Time) *retention.Inserter {
	return newDefaultInserter(repo, now, 0)
}

func newDefaultInserter(repo retention.Repo, now time.Time, defaultRuns int) *retention.Inserter {
	return retention.New(repo, "org-test", defaultRuns, nil, offline, timex.NewFakeAt(now), slog.New(slog.DiscardHandler))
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

	if _, err := inserter.Insert(context.Background(), exec, task); err != nil {
		t.Fatalf("Insert: %v", err)
	}
	want := now.Add(-500 * time.Millisecond).UnixMilli()
	if repo.softDeleteAgeMS != want {
		t.Fatalf("soft-delete age threshold: want %d, got %d", want, repo.softDeleteAgeMS)
	}
}

func TestInsert_SoftDeleteError_Swallowed(t *testing.T) {
	repo := &fakeRepo{softDeleteErr: errors.New("boom")}
	inserter := newInserter(repo, time.UnixMilli(0))
	task := domain.Task{ID: "task1", RetentionRuns: new(3)}
	exec := domain.Execution{ID: "exec1", TaskID: "task1"}

	got, err := inserter.Insert(context.Background(), exec, task)
	if err != nil {
		t.Fatalf("Insert must not propagate soft-delete error: %v", err)
	}
	if got.ID != "exec1" {
		t.Fatalf("inserted exec: %q", got.ID)
	}
}

func TestInsert_InsertError_Bubbles(t *testing.T) {
	want := errors.New("constraint")
	repo := &fakeRepo{insertErr: want}
	inserter := newInserter(repo, time.UnixMilli(0))
	task := domain.Task{ID: "task1", RetentionRuns: new(3)}
	exec := domain.Execution{ID: "exec1", TaskID: "task1"}

	_, err := inserter.Insert(context.Background(), exec, task)
	if !errors.Is(err, want) {
		t.Fatalf("Insert error: want %v, got %v", want, err)
	}
	if repo.softDeleteCalled != 0 {
		t.Fatalf("soft-delete must not run when insert failed; got %d", repo.softDeleteCalled)
	}
}

// A task without retention of its own keeps the station default.
func TestInsert_NoTaskRetention_UsesDefault(t *testing.T) {
	repo := &fakeRepo{}
	inserter := newDefaultInserter(repo, time.UnixMilli(5000), 1000)
	task := domain.Task{ID: "task1"}

	if _, err := inserter.Insert(context.Background(), domain.Execution{ID: "exec1", TaskID: "task1"}, task); err != nil {
		t.Fatalf("Insert: %v", err)
	}
	if repo.softDeleteCalled != 1 || repo.softDeleteKeepN != 1000 || repo.softDeleteAgeMS != 0 {
		t.Fatalf("soft-delete: calls=%d keepN=%d age=%d, want 1, 1000, 0",
			repo.softDeleteCalled, repo.softDeleteKeepN, repo.softDeleteAgeMS)
	}
}

// The org's override beats the station default, read once per Inserter, and
// 0 there keeps everything.
func TestInsert_OrgOverride_BeatsDefault(t *testing.T) {
	for _, tc := range []struct {
		org       int
		wantCalls int
	}{{50, 2}, {0, 0}} {
		repo := &fakeRepo{orgRetention: domain.OrgRetention{Runs: new(tc.org)}}
		inserter := newDefaultInserter(repo, time.UnixMilli(5000), 1000)
		for _, id := range []string{"exec1", "exec2"} {
			if _, err := inserter.Insert(context.Background(), domain.Execution{ID: id, TaskID: "task1"}, domain.Task{ID: "task1"}); err != nil {
				t.Fatalf("Insert: %v", err)
			}
		}
		if repo.softDeleteCalled != tc.wantCalls || (tc.wantCalls > 0 && repo.softDeleteKeepN != tc.org) || repo.orgSettingRead != 1 {
			t.Fatalf("org %d: soft-delete calls=%d keepN=%d reads=%d, want %d, %d, 1",
				tc.org, repo.softDeleteCalled, repo.softDeleteKeepN, repo.orgSettingRead, tc.wantCalls, tc.org)
		}
	}
}

// The task's own run count beats the default.
func TestInsert_TaskRuns_BeatsDefault(t *testing.T) {
	repo := &fakeRepo{}
	inserter := newDefaultInserter(repo, time.UnixMilli(5000), 1000)
	task := domain.Task{ID: "task1", RetentionRuns: new(7)}

	if _, err := inserter.Insert(context.Background(), domain.Execution{ID: "exec1", TaskID: "task1"}, task); err != nil {
		t.Fatalf("Insert: %v", err)
	}
	if repo.softDeleteKeepN != 7 {
		t.Fatalf("soft-delete keepN: want 7, got %d", repo.softDeleteKeepN)
	}
}

// An interval alone evicts by age: no count limit (keepN 0), and the default
// doesn't sneak a run floor back in.
func TestInsert_IntervalOnly_EvictsByAge(t *testing.T) {
	now := time.UnixMilli(10_000)
	repo := &fakeRepo{}
	inserter := newDefaultInserter(repo, now, 1000)
	task := domain.Task{ID: "task1", RetentionInterval: new(time.Second)}

	if _, err := inserter.Insert(context.Background(), domain.Execution{ID: "exec1", TaskID: "task1"}, task); err != nil {
		t.Fatalf("Insert: %v", err)
	}
	if repo.softDeleteCalled != 1 || repo.softDeleteKeepN != 0 || repo.softDeleteAgeMS != 9_000 {
		t.Fatalf("soft-delete: calls=%d keepN=%d age=%d, want 1, 0, 9000",
			repo.softDeleteCalled, repo.softDeleteKeepN, repo.softDeleteAgeMS)
	}
}

func TestInsertCapped(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	zero, one := 0, 1
	cases := []struct {
		name         string
		task         domain.Task
		pendingCount int
		oldest       domain.Execution
		wantInsert   bool
		wantSkipped  []string // execution IDs marked skipped
		wantRaised   bool     // run.queue_full raised for the dropped new row
	}{
		{
			name:         "maxQueueSize 0 is uncapped",
			task:         domain.Task{ID: "t1", RunnerID: "r1", MaxQueueSize: &zero},
			pendingCount: 30,
			wantInsert:   true,
		},
		{
			name:       "unset maxQueueSize under the default cap inserts",
			task:       domain.Task{ID: "t1", RunnerID: "r1"},
			wantInsert: true,
		},
		{
			name:         "unset maxQueueSize caps at 1",
			task:         domain.Task{ID: "t1", RunnerID: "r1"},
			pendingCount: 1,
			wantRaised:   true,
		},
		{
			name:       "under cap inserts",
			task:       domain.Task{ID: "t1", RunnerID: "r1", MaxQueueSize: &one, ConcurrencyBehavior: domain.ConcurrencyBehaviorQueue},
			wantInsert: true,
		},
		{
			name:         "queue at cap drops the new row",
			task:         domain.Task{ID: "t1", RunnerID: "r1", MaxQueueSize: &one, ConcurrencyBehavior: domain.ConcurrencyBehaviorQueue},
			pendingCount: 1,
			wantRaised:   true,
		},
		{
			name:         "skip at cap drops the new row",
			task:         domain.Task{ID: "t1", RunnerID: "r1", MaxQueueSize: &one, ConcurrencyBehavior: domain.ConcurrencyBehaviorSkip},
			pendingCount: 1,
			wantRaised:   true,
		},
		{
			name:         "terminate at cap cancels the oldest and inserts",
			task:         domain.Task{ID: "t1", RunnerID: "r1", MaxQueueSize: &one, ConcurrencyBehavior: domain.ConcurrencyBehaviorTerminate},
			pendingCount: 1,
			oldest:       domain.Execution{ID: "old1"},
			wantInsert:   true,
			wantSkipped:  []string{"old1"},
			wantRaised:   true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeRepo{pendingCount: tc.pendingCount, oldestPending: tc.oldest}
			var raised []msg.NotificationRaisedEvent
			ins := retention.New(repo, "org1", 0, memQueueFullAlert(&raised), offline, timex.NewFakeAt(now), slog.New(slog.DiscardHandler))
			_, inserted, err := ins.InsertCapped(context.Background(), domain.Execution{ID: "new"}, tc.task)
			if err != nil {
				t.Fatalf("InsertCapped: %v", err)
			}
			if inserted != tc.wantInsert || (repo.insertCalled == 1) != tc.wantInsert {
				t.Errorf("inserted = %v (insert calls %d), want %v", inserted, repo.insertCalled, tc.wantInsert)
			}
			if len(repo.skipped) != len(tc.wantSkipped) {
				t.Errorf("skipped = %v, want %v", repo.skipped, tc.wantSkipped)
			}
			if got := len(raised) == 1 && raised[0].Kind == string(domain.KindRunQueueFull); got != tc.wantRaised || len(raised) > 1 {
				t.Errorf("raised = %+v, want queue_full raised = %v", raised, tc.wantRaised)
			}
		})
	}
}

// memQueueFullAlert is a QueueFullAlert recording what it raises.
func memQueueFullAlert(raised *[]msg.NotificationRaisedEvent) *retention.QueueFullAlert {
	return &retention.QueueFullAlert{
		Raise: func(_ context.Context, ev msg.NotificationRaisedEvent) { *raised = append(*raised, ev) },
		Flags: memstate.NewNotifyDedup(nil),
	}
}

// A queue that stays full behind an offline runner alerts once, not on every
// tick; the queue having room again re-arms the alert.
func TestInsertCapped_QueueFullOncePerEpisode(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	one := 1
	task := domain.Task{ID: "t1", RunnerID: "r1", MaxQueueSize: &one, ConcurrencyBehavior: domain.ConcurrencyBehaviorQueue}
	var raised []msg.NotificationRaisedEvent
	alert := memQueueFullAlert(&raised)
	tick := func(pending int) {
		t.Helper()
		ins := retention.New(&fakeRepo{pendingCount: pending}, "org1", 0, alert, offline, timex.NewFakeAt(now), slog.New(slog.DiscardHandler))
		if _, _, err := ins.InsertCapped(ctx, domain.Execution{ID: "new"}, task); err != nil {
			t.Fatal(err)
		}
	}
	tick(1)
	tick(1)
	tick(1)
	if len(raised) != 1 {
		t.Fatalf("raised %d times while the queue stayed full, want 1", len(raised))
	}
	tick(0) // queue drained: an execution is accepted
	tick(1)
	if len(raised) != 2 {
		t.Fatalf("raised %d times after a new episode, want 2", len(raised))
	}
}

// Runs a free slot is about to take don't count as queued.
func TestInsertCapped_FreeSlots(t *testing.T) {
	online := func(string, string) bool { return true }
	three := 3
	for name, tc := range map[string]struct {
		online  func(string, string) bool
		limit   *int
		counts  domain.QueueCounts
		waiting int
		want    bool
	}{
		"idle, no limits: a burst goes in":   {online, nil, domain.QueueCounts{}, 20, true},
		"offline: all of them wait":          {offline, nil, domain.QueueCounts{}, 1, false},
		"task limit leaves two free":         {online, &three, domain.QueueCounts{TaskActive: 1}, 2, true},
		"task limit leaves two, one waits":   {online, &three, domain.QueueCounts{TaskActive: 1}, 3, false},
		"task limit full":                    {online, &three, domain.QueueCounts{TaskActive: 3}, 1, false},
		"over the task limit":                {online, &three, domain.QueueCounts{TaskActive: 5}, 0, true},
		"runner limit is the tighter one":    {online, &three, domain.QueueCounts{RunnerActive: 1, RunnerLimit: 2}, 2, false},
		"runner limit with room for another": {online, &three, domain.QueueCounts{RunnerActive: 1, RunnerLimit: 2}, 1, true},
	} {
		t.Run(name, func(t *testing.T) {
			repo := &fakeRepo{pendingCount: tc.waiting, counts: tc.counts}
			ins := retention.New(repo, "org1", 0, nil, tc.online, timex.NewFakeAt(time.Unix(0, 0)), slog.New(slog.DiscardHandler))
			_, ok, err := ins.InsertCapped(context.Background(), domain.Execution{ID: "new"}, domain.Task{ID: "t1", RunnerID: "r1", ConcurrencyLimit: tc.limit})
			if err != nil || ok != tc.want {
				t.Fatalf("inserted = %v, %v, want %v", ok, err, tc.want)
			}
		})
	}
}

// A run evicted to make room is reported, so what follows it still runs.
func TestInsertCapped_ReportsEvicted(t *testing.T) {
	repo := &fakeRepo{pendingCount: 1, oldestPending: domain.Execution{ID: "old1"}}
	ins := newInserter(repo, time.Unix(0, 0))
	var got domain.Execution
	ins.OnSkipped = func(_ context.Context, e domain.Execution) { got = e }
	if _, _, err := ins.InsertCapped(context.Background(), domain.Execution{ID: "new"}, domain.Task{ID: "t1", RunnerID: "r1", ConcurrencyBehavior: domain.ConcurrencyBehaviorTerminate}); err != nil {
		t.Fatal(err)
	}
	if got.ID != "old1" || got.Status != domain.ExecutionStatusSkip || got.EndReason == nil || *got.EndReason != domain.EndReasonQueueLimit {
		t.Fatalf("evicted = %+v, want old1 skipped for the queue limit", got)
	}
}

// countingRepo counts pending rows from its own inserts, so racing callers
// see each other's writes the way they would in the database.
type countingRepo struct {
	fakeRepo
	mu       sync.Mutex
	inserted int
}

func (r *countingRepo) QueueCounts(context.Context, string, string) (domain.QueueCounts, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return domain.QueueCounts{Waiting: r.inserted}, nil
}

func (r *countingRepo) InsertExecutionPending(_ context.Context, exec domain.Execution) (domain.Execution, error) {
	runtime.Gosched() // widen the count-then-insert window
	r.mu.Lock()
	defer r.mu.Unlock()
	r.inserted++
	return exec, nil
}

// Concurrent enqueues on a full-but-one queue admit exactly one row, even
// through separate Inserters (each cycle builds its own).
func TestInsertCapped_ConcurrentCallersRespectCap(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	one := 1
	task := domain.Task{ID: "t1", RunnerID: "r1", MaxQueueSize: &one, ConcurrencyBehavior: domain.ConcurrencyBehaviorQueue}
	repo := &countingRepo{}
	var wg sync.WaitGroup
	for range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ins := retention.New(repo, "org1", 0, nil, offline, timex.NewFakeAt(now), slog.New(slog.DiscardHandler))
			if _, _, err := ins.InsertCapped(context.Background(), domain.Execution{ID: "new"}, task); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if repo.inserted != 1 {
		t.Fatalf("inserted %d rows, want 1 (maxQueueSize=1)", repo.inserted)
	}
}

// A run counts as late from when it is due: now, or the end of a retry's
// backoff.
func TestInsert_ArmsLateAlert(t *testing.T) {
	now := time.Unix(1700000000, 0)
	past, backoff := now.Add(-time.Hour), now.Add(time.Hour)
	for name, tc := range map[string]struct{ after, due *time.Time }{
		"now": {nil, &now}, "past dispatch_after": {&past, &now}, "retry backoff": {&backoff, &backoff},
	} {
		repo := &fakeRepo{}
		if _, err := newInserter(repo, now).Insert(context.Background(), domain.Execution{ID: "x", DispatchAfter: tc.after}, domain.Task{ID: "task1"}); err != nil {
			t.Fatal(err)
		}
		if got := repo.insertedExecs[0].AlertAt; got == nil || !got.Equal(tc.due.Add(domain.LateStartAfter)) {
			t.Errorf("%s: alert at %v, want %v", name, got, tc.due.Add(domain.LateStartAfter))
		}
	}
}
