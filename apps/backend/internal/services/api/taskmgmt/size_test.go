package taskmgmt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/runwisp/station-backend/internal/domain"
)

// A task's description, script and env are bounded on create, update and
// sync, and an org holds at most maxOrgTasks, across its runners.
func TestTaskSizeAndCountBounded(t *testing.T) {
	ctx := context.Background()
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "r")
	big := strings.Repeat("x", maxTaskScript)
	script := json.RawMessage(`"` + big + `"`)
	for name, in := range map[string]CreateTaskInput{
		"description": {Description: big[:maxTaskDescription+1]},
		"script":      {Script: script},
		"env":         {Env: map[string]string{"K": big[:domain.MaxEnvBytes]}},
	} {
		in.RunnerIDs, in.Name, in.Kind = []string{"r"}, name, domain.KindTask
		if _, err := createOne(svc, ctx, "org-1", in); !errors.Is(err, ErrInvalid) {
			t.Errorf("create with oversized %s: err = %v, want ErrInvalid", name, err)
		}
	}
	ok, err := createOne(svc, ctx, "org-1", CreateTaskInput{RunnerIDs: []string{"r"}, Name: "ok", Kind: domain.KindTask})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpdateTask(ctx, "org-1", ok.Task.ID, UpdateTaskInput{Script: &script}); !errors.Is(err, ErrInvalid) {
		t.Errorf("update with oversized script: err = %v, want ErrInvalid", err)
	}
	if err := normalizeSyncTask(&SyncTaskInput{Name: "s", Description: big[:maxTaskDescription+1]}); !errors.Is(err, ErrInvalid) {
		t.Errorf("sync with oversized description: err = %v, want ErrInvalid", err)
	}

	r, _, _ := repo.Open(ctx, "org-1")
	store := r.(*fakeRepo).s
	for i := len(store.tasks); i < maxOrgTasks; i++ {
		id := fmt.Sprint("seed", i)
		store.tasks[id] = domain.Task{ID: id, RunnerID: "other", Name: id}
	}
	if _, err := createOne(svc, ctx, "org-1", CreateTaskInput{RunnerIDs: []string{"r"}, Name: "one-more", Kind: domain.KindTask}); !errors.Is(err, ErrInvalid) {
		t.Errorf("create past maxOrgTasks: err = %v, want ErrInvalid", err)
	}
}

// An audit retention past a century is refused: in nanoseconds it would wrap
// around to minutes and erase the log on the next audit write.
func TestOrgAuditRetentionBounded(t *testing.T) {
	svc, _, _ := newService()
	for days, ok := range map[int]bool{domain.MaxAuditDays: true, domain.MaxAuditDays + 1: false, 213_504: false} {
		err := svc.SetOrgRetention(context.Background(), "org-1", domain.OrgRetention{AuditDays: &days})
		if (err == nil) != ok {
			t.Errorf("auditDays %d: err = %v", days, err)
		}
	}
}

// A task holds at most maxTaskSchedules schedules and maxTaskTriggers
// triggers, from the API and from a daemon's sync.
func TestTaskScheduleAndTriggerCountBounded(t *testing.T) {
	ctx := context.Background()
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "r")
	scheds := make([]ScheduleInput, maxTaskSchedules+1)
	for i := range scheds {
		scheds[i] = ScheduleInput{Cron: fmt.Sprintf("%d * * * *", i%60)}
	}
	trigs := make([]TriggerInput, maxTaskTriggers+1)
	if _, err := createOne(svc, ctx, "org-1", CreateTaskInput{RunnerIDs: []string{"r"}, Name: "s", Kind: domain.KindTask, Schedules: &scheds}); !errors.Is(err, ErrInvalid) {
		t.Errorf("create with too many schedules: err = %v, want ErrInvalid", err)
	}
	if _, err := createOne(svc, ctx, "org-1", CreateTaskInput{RunnerIDs: []string{"r"}, Name: "t", Kind: domain.KindTask, Triggers: &trigs}); !errors.Is(err, ErrInvalid) {
		t.Errorf("create with too many triggers: err = %v, want ErrInvalid", err)
	}
	if err := normalizeSyncTask(&SyncTaskInput{Name: "s", Schedules: scheds}); !errors.Is(err, ErrInvalid) {
		t.Errorf("sync with too many schedules: err = %v, want ErrInvalid", err)
	}
}
