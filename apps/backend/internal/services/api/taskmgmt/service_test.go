package taskmgmt

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/testutil"
	"github.com/runwisp/station-backend/internal/testutil/pubrec"
)

func newService() (*Service, *fakeRepoFor, *pubrec.Publisher) {
	repo := newFakeRepoFor()
	pub := &pubrec.Publisher{}
	clock := timex.System()
	return New(repo, pub, memstate.NewWakeIndex(), memstate.NewConnectionRegistry(memstate.ConnRegistryDeps{}), clock, nil), repo, pub
}

func seedRunner(t *testing.T, repo *fakeRepoFor, orgID, runnerID string) {
	t.Helper()
	r, _, _ := repo.Open(context.Background(), orgID)
	r.(*fakeRepo).s.runners[runnerID] = domain.Runner{ID: runnerID, Enabled: true}
}

func TestCreateTaskMinimal(t *testing.T) {
	svc, repo, pub := newService()
	seedRunner(t, repo, "org-1", "runner-a")
	out, err := createOne(svc, context.Background(), "org-1", CreateTaskInput{
		RunnerIDs: []string{"runner-a"},
		Name:      "hello",
		Kind:      domain.KindTask,
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.Task.ID == "" || out.Task.Name != "hello" || out.Task.Distribution != domain.DistributionLoadBalanced {
		t.Fatalf("unexpected task: %+v", out.Task)
	}
	if got := pubrec.Topics[msg.ScheduleEvent](pub); len(got) != 0 {
		t.Fatalf("schedule events = %v, want none", got)
	}
}

func TestCreateTaskWithSchedulePublishesEvent(t *testing.T) {
	svc, repo, pub := newService()
	seedRunner(t, repo, "org-1", "runner-a")
	enabled := true
	out, err := createOne(svc, context.Background(), "org-1", CreateTaskInput{
		RunnerIDs: []string{"runner-a"},
		Name:      "hello",
		Kind:      domain.KindTask,
		Schedules: &[]ScheduleInput{{Cron: "*/1 * * * *", Timezone: "UTC", Enabled: &enabled}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Schedules) != 1 {
		t.Fatalf("schedules = %d, want 1", len(out.Schedules))
	}
	if got := pubrec.Topics[msg.ScheduleEvent](pub); !slices.Equal(got, []string{msg.TopicScheduleUpsert("org-1")}) {
		t.Fatalf("schedule events = %v, want one %s", got, msg.TopicScheduleUpsert("org-1"))
	}
}

func TestCreateTaskUnknownRunner(t *testing.T) {
	svc, _, _ := newService()
	_, err := createOne(svc, context.Background(), "org-1", CreateTaskInput{
		RunnerIDs: []string{"missing"},
		Name:      "x",
		Kind:      domain.KindTask,
	})
	if !errors.Is(err, ErrUnknownRunner) {
		t.Fatalf("err = %v, want ErrUnknownRunner", err)
	}
}

func TestCreateTaskInvalidCron(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "r")
	_, err := createOne(svc, context.Background(), "org-1", CreateTaskInput{
		RunnerIDs: []string{"r"},
		Name:      "x",
		Kind:      domain.KindTask,
		Schedules: &[]ScheduleInput{{Cron: "this is not a cron", Timezone: "UTC"}},
	})
	if !errors.Is(err, ErrInvalidCron) {
		t.Fatalf("err = %v, want ErrInvalidCron", err)
	}
}

func TestCreateTaskInvalidTimezone(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "r")
	_, err := createOne(svc, context.Background(), "org-1", CreateTaskInput{
		RunnerIDs: []string{"r"},
		Name:      "x",
		Kind:      domain.KindTask,
		Schedules: &[]ScheduleInput{{Cron: "* * * * *", Timezone: "Mars/Olympus_Mons"}},
	})
	if !errors.Is(err, ErrInvalidTimezone) {
		t.Fatalf("err = %v, want ErrInvalidTimezone", err)
	}
}

func TestCreateTaskRetentionRoundTrip(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "r")
	runs := 5
	interval := 30 * 24 * time.Hour
	out, err := createOne(svc, context.Background(), "org-1", CreateTaskInput{
		RunnerIDs:         []string{"r"},
		Name:              "x",
		Kind:              domain.KindTask,
		RetentionRuns:     &runs,
		RetentionInterval: &interval,
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if out.Task.RetentionRuns == nil || *out.Task.RetentionRuns != 5 {
		t.Fatalf("retentionRuns: got %v, want 5", out.Task.RetentionRuns)
	}
	if out.Task.RetentionInterval == nil || *out.Task.RetentionInterval != interval {
		t.Fatalf("retentionInterval: got %v, want %v", out.Task.RetentionInterval, interval)
	}
}

func TestCreateTaskInvalidRetentionRuns(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "r")
	zero := 0
	_, err := createOne(svc, context.Background(), "org-1", CreateTaskInput{
		RunnerIDs:     []string{"r"},
		Name:          "x",
		Kind:          domain.KindTask,
		RetentionRuns: &zero,
	})
	if !errors.Is(err, ErrInvalidRetention) {
		t.Fatalf("err = %v, want ErrInvalidRetention", err)
	}
}

func TestCreateTaskInvalidRetentionInterval(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "r")
	zero := time.Duration(0)
	_, err := createOne(svc, context.Background(), "org-1", CreateTaskInput{
		RunnerIDs:         []string{"r"},
		Name:              "x",
		Kind:              domain.KindTask,
		RetentionInterval: &zero,
	})
	if !errors.Is(err, ErrInvalidRetention) {
		t.Fatalf("err = %v, want ErrInvalidRetention", err)
	}
}

func TestUpdateTaskRunnerImmutable(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "r")
	created, err := createOne(svc, context.Background(), "org-1", CreateTaskInput{RunnerIDs: []string{"r"}, Name: "n", Kind: domain.KindTask})
	if err != nil {
		t.Fatal(err)
	}
	other := "other"
	_, err = svc.UpdateTask(context.Background(), "org-1", created.Task.ID, UpdateTaskInput{RunnerID: &other})
	if !errors.Is(err, ErrRunnerIDImmutable) {
		t.Fatalf("err = %v, want ErrRunnerIDImmutable", err)
	}
}

func TestUpdateTaskRejectsSelfTrigger(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "r")
	created, err := createOne(svc, context.Background(), "org-1", CreateTaskInput{RunnerIDs: []string{"r"}, Name: "n", Kind: domain.KindTask})
	if err != nil {
		t.Fatal(err)
	}
	self := []TriggerInput{{TargetTaskID: created.Task.ID, Condition: domain.TaskTriggerOnSuccess}}
	_, err = svc.UpdateTask(context.Background(), "org-1", created.Task.ID, UpdateTaskInput{Triggers: &self})
	if !errors.Is(err, ErrSelfTrigger) {
		t.Fatalf("err = %v, want ErrSelfTrigger", err)
	}
}

func TestUpdateTaskRemoveSchedulesPublishesDelete(t *testing.T) {
	svc, repo, pub := newService()
	seedRunner(t, repo, "org-1", "r")
	created, err := createOne(svc, context.Background(), "org-1", CreateTaskInput{
		RunnerIDs: []string{"r"},
		Name:      "n",
		Kind:      domain.KindTask,
		Schedules: &[]ScheduleInput{{Cron: "* * * * *", Timezone: "UTC"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	pub.Reset()
	empty := []ScheduleInput{}
	_, err = svc.UpdateTask(context.Background(), "org-1", created.Task.ID, UpdateTaskInput{Schedules: &empty})
	if err != nil {
		t.Fatal(err)
	}
	if got := pubrec.Topics[msg.ScheduleEvent](pub); !slices.Equal(got, []string{msg.TopicScheduleDelete("org-1")}) {
		t.Fatalf("schedule events = %v, want one %s", got, msg.TopicScheduleDelete("org-1"))
	}
}

func TestDeleteTaskPublishesDelete(t *testing.T) {
	svc, repo, pub := newService()
	seedRunner(t, repo, "org-1", "r")
	created, err := createOne(svc, context.Background(), "org-1", CreateTaskInput{RunnerIDs: []string{"r"}, Name: "n", Kind: domain.KindTask})
	if err != nil {
		t.Fatal(err)
	}
	pub.Reset()
	if err := svc.DeleteTask(context.Background(), "org-1", created.Task.ID); err != nil {
		t.Fatal(err)
	}
	if got := pubrec.Topics[msg.ScheduleEvent](pub); !slices.Equal(got, []string{msg.TopicScheduleDelete("org-1")}) {
		t.Fatalf("schedule events = %v, want one %s", got, msg.TopicScheduleDelete("org-1"))
	}
}

func TestDeleteTaskPurgesLogArchives(t *testing.T) {
	svc, repo, _ := newService()
	archives := &testutil.Archives{}
	svc.SetArchives(archives)
	seedRunner(t, repo, "org-1", "r")
	created, err := createOne(svc, context.Background(), "org-1", CreateTaskInput{RunnerIDs: []string{"r"}, Name: "n", Kind: domain.KindTask})
	if err != nil {
		t.Fatal(err)
	}
	logPath := "org-1/r/e1.log"
	r, _, _ := repo.Open(context.Background(), "org-1")
	r.(*fakeRepo).s.executions[created.Task.ID] = []domain.Execution{
		{ID: "e1", TaskID: created.Task.ID, LogPath: &logPath},
		{ID: "e2", TaskID: created.Task.ID},
	}
	if err := svc.DeleteTask(context.Background(), "org-1", created.Task.ID); err != nil {
		t.Fatal(err)
	}
	if len(archives.Deletes) != 1 || len(archives.Deletes[0]) != 1 || archives.Deletes[0][0] != logPath {
		t.Fatalf("log deletes = %+v, want one call for %s", archives.Deletes, logPath)
	}
}

// A failed archive delete keeps the task, so a retry can finish the job.
func TestDeleteTaskKeepsTaskWhenArchiveDeleteFails(t *testing.T) {
	svc, repo, _ := newService()
	svc.SetArchives(&testutil.Archives{Err: errors.New("disk gone")})
	seedRunner(t, repo, "org-1", "r")
	created, err := createOne(svc, context.Background(), "org-1", CreateTaskInput{RunnerIDs: []string{"r"}, Name: "n", Kind: domain.KindTask})
	if err != nil {
		t.Fatal(err)
	}
	logPath := "org-1/r/e1.log"
	r, _, _ := repo.Open(context.Background(), "org-1")
	r.(*fakeRepo).s.executions[created.Task.ID] = []domain.Execution{{ID: "e1", TaskID: created.Task.ID, LogPath: &logPath}}
	if err := svc.DeleteTask(context.Background(), "org-1", created.Task.ID); err == nil {
		t.Fatal("delete succeeded although its archives couldn't be deleted")
	}
	if _, err := svc.GetTask(context.Background(), "org-1", created.Task.ID); err != nil {
		t.Fatalf("task gone after a failed archive delete: %v", err)
	}
}

func TestGetTaskNotFound(t *testing.T) {
	svc, _, _ := newService()
	_, err := svc.GetTask(context.Background(), "org-1", "missing")
	if !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("err = %v, want ErrTaskNotFound", err)
	}
}

// TestServiceNeverGetsSchedulesOrTriggers: the scheduler never fires a
// service, so it can't be created with schedules, keep them when a task turns
// into one, or be a trigger target.
func TestServiceNeverGetsSchedulesOrTriggers(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "r")
	ctx := context.Background()
	sched := &[]ScheduleInput{{Cron: "*/5 * * * *", Timezone: "UTC"}}

	if _, err := createOne(svc, ctx, "org-1", CreateTaskInput{RunnerIDs: []string{"r"}, Name: "svc", Kind: domain.KindService, Schedules: sched}); !errors.Is(err, ErrServiceSchedules) {
		t.Fatalf("create service with schedules: err = %v", err)
	}
	cron, err := createOne(svc, ctx, "org-1", CreateTaskInput{RunnerIDs: []string{"r"}, Name: "cron", Kind: domain.KindTask, Schedules: sched})
	if err != nil {
		t.Fatal(err)
	}
	service := domain.KindService
	if _, err := svc.UpdateTask(ctx, "org-1", cron.Task.ID, UpdateTaskInput{Kind: &service}); !errors.Is(err, ErrServiceSchedules) {
		t.Fatalf("turn scheduled task into service: err = %v", err)
	}
	if _, err := svc.UpdateTask(ctx, "org-1", cron.Task.ID, UpdateTaskInput{Kind: &service, Schedules: &[]ScheduleInput{}}); err != nil {
		t.Fatalf("turn into service dropping schedules: %v", err)
	}
	if _, err := createOne(svc, ctx, "org-1", CreateTaskInput{RunnerIDs: []string{"r"}, Name: "src", Kind: domain.KindTask,
		Triggers: &[]TriggerInput{{TargetTaskID: cron.Task.ID}}}); !errors.Is(err, ErrServiceTriggerTarget) {
		t.Fatalf("trigger a service: err = %v", err)
	}
}
