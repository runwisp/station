package taskmgmt

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

// capturePublisher records every published payload (not just ScheduleEvent like
// recordingPublisher) so the service-command tests can assert on the apply /
// control commands.
type capturePublisher struct {
	mu    sync.Mutex
	calls []captured
}

type captured struct {
	topic   string
	payload any
}

func (p *capturePublisher) Publish(_ context.Context, topic string, payload any) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = append(p.calls, captured{topic, payload})
	return nil
}

func (p *capturePublisher) applies() []msg.ServiceApplyCmd {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []msg.ServiceApplyCmd
	for _, c := range p.calls {
		if cmd, ok := c.payload.(msg.ServiceApplyCmd); ok {
			out = append(out, cmd)
		}
	}
	return out
}

func (p *capturePublisher) controls() []msg.ServiceControlCmd {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []msg.ServiceControlCmd
	for _, c := range p.calls {
		if cmd, ok := c.payload.(msg.ServiceControlCmd); ok {
			out = append(out, cmd)
		}
	}
	return out
}

// fakeStatusReader is an in-memory core.ServiceStatusReader.
type fakeStatusReader struct {
	statuses map[string]domain.ServiceStatus // key: orgID|runnerID|taskID
}

func (f *fakeStatusReader) GetServiceStatus(_ context.Context, orgID, runnerID, taskID string) (domain.ServiceStatus, bool, error) {
	st, ok := f.statuses[orgID+"|"+runnerID+"|"+taskID]
	return st, ok, nil
}

func newServiceWithCapture() (*Service, *fakeRepoFor, *capturePublisher, *fakeStatusReader) {
	repo := newFakeRepoFor()
	pub := &capturePublisher{}
	status := &fakeStatusReader{statuses: map[string]domain.ServiceStatus{}}
	return New(repo, pub, memstate.NewWakeIndex(), status, timex.System(), nil), repo, pub, status
}

func serviceScript() json.RawMessage {
	return json.RawMessage(`{"type":"shell","script":"sleep 1"}`)
}

func TestCreateServiceTaskPublishesApplyWithAutostart(t *testing.T) {
	svc, repo, pub, _ := newServiceWithCapture()
	seedRunner(t, repo, "org-1", "runner-a")
	insts := 2
	out, err := svc.CreateTask(context.Background(), "org-1", CreateTaskInput{
		RunnerID:  "runner-a",
		Name:      "svc",
		Kind:      domain.KindService,
		Instances: &insts,
		Autostart: true,
		Script:    serviceScript(),
	})
	if err != nil {
		t.Fatal(err)
	}
	applies := pub.applies()
	if len(applies) != 1 {
		t.Fatalf("apply cmds = %d, want 1", len(applies))
	}
	a := applies[0]
	if a.TaskID != out.Task.ID || a.RunnerID != "runner-a" || a.Instances != 2 {
		t.Errorf("apply = %+v", a)
	}
	if !a.Running {
		t.Errorf("create must honor Autostart=true, got false")
	}
}

func TestCreateServiceTaskAutostartFalseNotForced(t *testing.T) {
	svc, repo, pub, _ := newServiceWithCapture()
	seedRunner(t, repo, "org-1", "runner-a")
	insts := 1
	if _, err := svc.CreateTask(context.Background(), "org-1", CreateTaskInput{
		RunnerID: "runner-a", Name: "svc", Kind: domain.KindService, Instances: &insts,
		Autostart: false, Script: serviceScript(),
	}); err != nil {
		t.Fatal(err)
	}
	applies := pub.applies()
	if len(applies) != 1 || applies[0].Running {
		t.Fatalf("autostart must stay false on create, got %+v", applies)
	}
}

func TestCreateNonServiceTaskPublishesNoApply(t *testing.T) {
	svc, repo, pub, _ := newServiceWithCapture()
	seedRunner(t, repo, "org-1", "runner-a")
	if _, err := svc.CreateTask(context.Background(), "org-1", CreateTaskInput{
		RunnerID: "runner-a", Name: "plain", Kind: domain.KindTask,
	}); err != nil {
		t.Fatal(err)
	}
	if applies := pub.applies(); len(applies) != 0 {
		t.Fatalf("plain task must not publish service:apply, got %+v", applies)
	}
}

