package dispatchmgmt

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/testutil"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

// trashRepo applies every soft-delete/restore.
type trashRepo struct{ fakeRepo }

func (*trashRepo) SoftDeleteExecution(context.Context, string, time.Time) (bool, error) {
	return true, nil
}
func (*trashRepo) RestoreExecution(context.Context, string, time.Time) (bool, error) {
	return true, nil
}

type trashRepoFor struct{ repo *trashRepo }

func (f trashRepoFor) Open(context.Context, string) (Repo, func(), error) {
	return f.repo, func() {}, nil
}

// TestBulkDeleteBumpsWake: trashing rows gives the org a purge deadline, so
// the scheduler must re-park it; a restore adds none and leaves the wake.
func TestBulkDeleteBumpsWake(t *testing.T) {
	wake := memstate.NewWakeIndex()
	svc := New(Deps{
		Repo:  trashRepoFor{repo: &trashRepo{}},
		Wake:  wake,
		Clock: timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)),
	})
	ctx := context.Background()

	if _, err := svc.BulkRestore(ctx, "org1", []string{"e1"}); err != nil {
		t.Fatal(err)
	}
	if testutil.Bumped(wake, "org1") {
		t.Fatal("restore bumped the wake")
	}
	if _, err := svc.BulkDelete(ctx, "org1", []string{"e1", "e2"}); err != nil {
		t.Fatal(err)
	}
	if !testutil.Bumped(wake, "org1") {
		t.Fatal("delete did not bump the wake")
	}
}

type auditRecorder struct{ entries []domain.AuditEntry }

func (a *auditRecorder) Record(_ context.Context, _ string, e domain.AuditEntry) {
	a.entries = append(a.entries, e)
}

// A bulk operation's audit event names the runs it changed, not just a count.
func TestBulkDeleteAuditsRunIDs(t *testing.T) {
	audit := &auditRecorder{}
	svc := New(Deps{Repo: trashRepoFor{repo: &trashRepo{}}, Wake: memstate.NewWakeIndex(), Audit: audit,
		Clock: timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))})
	if _, err := svc.BulkDelete(context.Background(), "org1", []string{"e1", "e2"}); err != nil {
		t.Fatal(err)
	}
	if len(audit.entries) != 1 || audit.entries[0].Action != "run.bulk_delete" ||
		!slices.Equal(audit.entries[0].Details["runIds"].([]string), []string{"e1", "e2"}) {
		t.Fatalf("audit = %+v", audit.entries)
	}
}

// Rerun checks the old run's values against the task's current parameters,
// like a manual run: a run missing a now-required parameter is skipped.
func TestBulkRerunSkipsInvalidInputs(t *testing.T) {
	exec := domain.Execution{ID: "e1", TaskID: "task1", RunnerID: "r1", Status: domain.ExecutionStatusOK,
		InputValues: map[string]string{"env": "prod"}}
	repo := &fakeRepo{
		runner: domain.Runner{ID: "r1", Enabled: true},
		task:   domain.Task{ID: "task1", RunnerID: "r1", Enabled: true},
		exec:   &exec,
	}
	pub := &countingPublisher{}
	svc := New(Deps{Repo: fakeRepoFor{repo: repo}, Publisher: pub,
		Clock: timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))})
	ctx := context.Background()

	res, err := svc.BulkRerun(ctx, "org1", []string{"e1"}, nil)
	if err != nil || res[0].Outcome != BulkOutcomeOK || pub.enqueues != 1 {
		t.Fatalf("valid rerun: %+v, %v, enqueues=%d", res, err, pub.enqueues)
	}

	repo.task.InputDefinition = domain.InputDefinition{"region": {Required: true}}
	res, err = svc.BulkRerun(ctx, "org1", []string{"e1"}, nil)
	if err != nil || res[0].Outcome != BulkOutcomeSkipped || pub.enqueues != 1 {
		t.Fatalf("rerun missing a required parameter: %+v, %v, enqueues=%d", res, err, pub.enqueues)
	}
	// The dashboard names why.
	if res[0].Reason == "" {
		t.Fatalf("skipped rerun has no reason: %+v", res[0])
	}
}

// Rerunning with values the task wouldn't use on its own is choosing them, so
// it needs the inputs scope to cover the task; the task's own values don't.
func TestBulkRerunInputsNeedScope(t *testing.T) {
	exec := domain.Execution{ID: "e1", TaskID: "task1", RunnerID: "r1", Status: domain.ExecutionStatusOK,
		InputValues: map[string]string{"env": "prod"}}
	repo := &fakeRepo{
		runner: domain.Runner{ID: "r1", Enabled: true},
		task:   domain.Task{ID: "task1", RunnerID: "r1", Enabled: true, InputValues: map[string]string{"env": "staging"}},
		exec:   &exec,
	}
	svc := New(Deps{Repo: fakeRepoFor{repo: repo}, Publisher: &countingPublisher{},
		Clock: timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))})
	ctx := context.Background()

	for _, tc := range []struct {
		name   string
		values map[string]string
		inputs *domain.TaskScope
		want   BulkOutcome
	}{
		{"chosen values, no scope", map[string]string{"env": "prod"}, &domain.TaskScope{}, BulkOutcomeForbidden},
		{"chosen values, task in scope", map[string]string{"env": "prod"}, &domain.TaskScope{TaskIDs: []string{"task1"}}, BulkOutcomeOK},
		{"chosen values, runner in scope", map[string]string{"env": "prod"}, &domain.TaskScope{RunnerIDs: []string{"r1"}}, BulkOutcomeOK},
		{"chosen values, global", map[string]string{"env": "prod"}, nil, BulkOutcomeOK},
		{"task's own values", map[string]string{"env": "staging"}, &domain.TaskScope{}, BulkOutcomeOK},
	} {
		exec.InputValues = tc.values
		res, err := svc.BulkRerun(ctx, "org1", []string{"e1"}, tc.inputs)
		if err != nil || res[0].Outcome != tc.want {
			t.Errorf("%s: %+v, %v; want %s", tc.name, res, err, tc.want)
		}
	}
}

// Disabling a task stops only its automatic runs: a rerun of one of its runs
// starts, as Run now does. Listed twice, the run is rerun once.
func TestBulkRerunDisabledTask(t *testing.T) {
	exec := domain.Execution{ID: "e1", TaskID: "task1", RunnerID: "r1", Status: domain.ExecutionStatusErr}
	repo := &fakeRepo{
		runner: domain.Runner{ID: "r1", Enabled: true},
		task:   domain.Task{ID: "task1", RunnerID: "r1", Enabled: false},
		exec:   &exec,
	}
	pub := &countingPublisher{}
	svc := New(Deps{Repo: fakeRepoFor{repo: repo}, Publisher: pub,
		Clock: timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))})

	res, err := svc.BulkRerun(context.Background(), "org1", []string{"e1", "e1"}, nil)
	if err != nil || res[0].Outcome != BulkOutcomeOK || pub.enqueues != 1 {
		t.Fatalf("rerun of a disabled task: %+v, %v, enqueues=%d", res, err, pub.enqueues)
	}
	if len(res) != 2 || res[1].Outcome != BulkOutcomeSkipped {
		t.Fatalf("the same run listed twice: %+v", res)
	}
}

// flakyPublisher refuses the second command.
type flakyPublisher struct{ calls int }

func (p *flakyPublisher) publish() error {
	if p.calls++; p.calls == 2 {
		return errors.New("queue full")
	}
	return nil
}
func (p *flakyPublisher) PublishEnqueueCmd(context.Context, string, msg.ExecutionEnqueueCmd) error {
	return p.publish()
}
func (p *flakyPublisher) PublishReport(context.Context, string, msg.ExecutionUpdateEvent) error {
	return p.publish()
}

// One run's failure leaves the others' results and audit event in place.
func TestBulkPartialFailure(t *testing.T) {
	exec := domain.Execution{TaskID: "task1", RunnerID: "r1"}
	repo := &fakeRepo{
		runner: domain.Runner{ID: "r1", Enabled: true},
		task:   domain.Task{ID: "task1", RunnerID: "r1", Enabled: true},
		exec:   &exec,
	}
	audit := &auditRecorder{}
	pub := &flakyPublisher{}
	svc := New(Deps{Repo: fakeRepoFor{repo: repo}, Publisher: pub, Audit: audit,
		Clock: timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))})
	ctx := context.Background()

	for _, op := range []struct {
		status domain.ExecutionStatus
		run    func(ids []string) ([]BulkItemResult, error)
	}{
		{domain.ExecutionStatusOK, func(ids []string) ([]BulkItemResult, error) { return svc.BulkRerun(ctx, "org1", ids, nil) }},
		{domain.ExecutionStatusRunning, func(ids []string) ([]BulkItemResult, error) { return svc.BulkCancel(ctx, "org1", ids) }},
	} {
		exec.Status, pub.calls, audit.entries = op.status, 0, nil
		res, err := op.run([]string{"e1", "e2", "e3"})
		if err != nil || len(res) != 3 || res[0].Outcome != BulkOutcomeOK || res[2].Outcome != BulkOutcomeOK ||
			res[1].Outcome != BulkOutcomeSkipped || res[1].ExecutionID != "e2" || res[1].Reason == "" || res[1].NewExecutionID != "" {
			t.Fatalf("%s: %+v, %v", op.status, res, err)
		}
		if len(audit.entries) != 1 || !slices.Equal(audit.entries[0].Details["runIds"].([]string), []string{"e1", "e3"}) {
			t.Fatalf("%s: audit = %+v", op.status, audit.entries)
		}
		pub.calls = 1
		if _, err := op.run([]string{"e1"}); err == nil {
			t.Fatalf("%s: a bulk operation that changed nothing reported no error", op.status)
		}
	}
}
