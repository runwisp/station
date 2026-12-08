package taskmgmt

import (
	"context"
	"testing"

	"github.com/runwisp/station-backend/internal/domain"
)

// auditSink keeps what the service recorded.
type auditSink struct{ entries []domain.AuditEntry }

func (a *auditSink) Record(_ context.Context, _ string, e domain.AuditEntry) {
	a.entries = append(a.entries, e)
}

// A task update is recorded once it committed, naming the task and saying
// its schedules changed.
func TestUpdateTaskRecordsAudit(t *testing.T) {
	svc, repo, _ := newService()
	audit := &auditSink{}
	svc.SetAudit(audit)
	seedRunner(t, repo, "org-1", "r")
	created, err := createOne(svc, context.Background(), "org-1", CreateTaskInput{RunnerIDs: []string{"r"}, Name: "backup", Kind: domain.KindTask})
	if err != nil {
		t.Fatal(err)
	}
	scheds := []ScheduleInput{{Cron: "0 * * * *", Timezone: "UTC"}}
	if _, err := svc.UpdateTask(context.Background(), "org-1", created.Task.ID, UpdateTaskInput{Schedules: &scheds}); err != nil {
		t.Fatal(err)
	}
	if len(audit.entries) != 2 {
		t.Fatalf("entries = %+v, want create then update", audit.entries)
	}
	got := audit.entries[1]
	if got.Action != "task.update" || got.TargetKind != "task" || got.TargetID != created.Task.ID ||
		got.TargetName != "backup" || got.Details["schedulesChanged"] != true {
		t.Fatalf("update entry = %+v", got)
	}

	// A rejected update records nothing.
	if _, err := svc.UpdateTask(context.Background(), "org-1", "missing", UpdateTaskInput{}); err == nil {
		t.Fatal("update of a missing task succeeded")
	}
	if len(audit.entries) != 2 {
		t.Fatalf("failed update was recorded: %+v", audit.entries[2:])
	}
}
