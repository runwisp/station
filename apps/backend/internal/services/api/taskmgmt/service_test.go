package taskmgmt

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

func newService() (*Service, *fakeRepoFor, *recordingPublisher) {
	repo := newFakeRepoFor()
	pub := &recordingPublisher{}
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
	out, err := svc.CreateTask(context.Background(), "org-1", CreateTaskInput{
		RunnerID: "runner-a",
		Name:     "hello",
		Kind:     domain.KindTask,
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.Task.ID == "" || out.Task.Name != "hello" || out.Task.Distribution != domain.DistributionLoadBalanced {
		t.Fatalf("unexpected task: %+v", out.Task)
	}
	if len(pub.events) != 0 {
		t.Fatalf("no schedule events expected, got %d", len(pub.events))
	}
}

func TestCreateTaskWithSchedulePublishesEvent(t *testing.T) {
	svc, repo, pub := newService()
	seedRunner(t, repo, "org-1", "runner-a")
	enabled := true
	out, err := svc.CreateTask(context.Background(), "org-1", CreateTaskInput{
		RunnerID:  "runner-a",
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
	if len(pub.events) != 1 {
		t.Fatalf("events = %d, want 1", len(pub.events))
	}
	if pub.events[0].Topic != msg.TopicScheduleUpsert("org-1") {
		t.Fatalf("topic = %q", pub.events[0].Topic)
	}
}

func TestCreateTaskUnknownRunner(t *testing.T) {
	svc, _, _ := newService()
	_, err := svc.CreateTask(context.Background(), "org-1", CreateTaskInput{
		RunnerID: "missing",
		Name:     "x",
		Kind:     domain.KindTask,
	})
	if !errors.Is(err, ErrUnknownRunner) {
		t.Fatalf("err = %v, want ErrUnknownRunner", err)
	}
}

func TestCreateTaskInvalidCron(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "r")
	_, err := svc.CreateTask(context.Background(), "org-1", CreateTaskInput{
		RunnerID:  "r",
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
	_, err := svc.CreateTask(context.Background(), "org-1", CreateTaskInput{
		RunnerID:  "r",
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
	out, err := svc.CreateTask(context.Background(), "org-1", CreateTaskInput{
		RunnerID:          "r",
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
	_, err := svc.CreateTask(context.Background(), "org-1", CreateTaskInput{
		RunnerID:      "r",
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
	_, err := svc.CreateTask(context.Background(), "org-1", CreateTaskInput{
		RunnerID:          "r",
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
	created, err := svc.CreateTask(context.Background(), "org-1", CreateTaskInput{RunnerID: "r", Name: "n", Kind: domain.KindTask})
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
	created, err := svc.CreateTask(context.Background(), "org-1", CreateTaskInput{RunnerID: "r", Name: "n", Kind: domain.KindTask})
	if err != nil {
		t.Fatal(err)
	}
	self := []TriggerInput{{TargetTaskID: created.Task.ID, Condition: domain.TaskTriggerOnSuccess}}
	_, err = svc.UpdateTask(context.Background(), "org-1", created.Task.ID, UpdateTaskInput{Triggers: &self})
	if !errors.Is(err, ErrSelfTrigger) {
		t.Fatalf("err = %v, want ErrSelfTrigger", err)
	}
}

