package forwarder

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/eventbus"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/protocol/daemon"
	"github.com/runwisp/station-backend/internal/testutil/pubrec"
)

func TestServiceApply_Mapped(t *testing.T) {
	sender := newSender(map[string][]string{"org-1:rnr-1": {"c-1", "c-2"}})
	sender.grant("c-1", "exec.shell")
	f := newForwarder(sender, &pubrec.Publisher{})

	f.handleServiceApply(msg.ServiceApplyCmd{
		OrgID: "org-1", RunnerID: "rnr-1", Service: domain.ServiceRef{TaskID: "tsk-7"},
		Script:    json.RawMessage(`{"type":"shell","script":"sleep 1"}`),
		Instances: 3, Running: true, RestartDelay: new(1500), RestartBackoff: "exponential",
		BackoffResetAfter: new(60000), Env: map[string]string{"K": "v"}, GracefulStop: new(4000),
		LogMaxSize: new(int64(2048)), LogOnFull: "drop_old", Failures: []string{"exit != 0"},
	})
	// c-2 lacks exec.shell: refused up front, nothing sent there.
	cmds := sender.sent(daemon.TypeServiceApply)
	if len(cmds) != 1 || cmds[0].connID != "c-1" || cmds[0].cmd.Requires[0] != "exec.shell" {
		t.Fatalf("sent = %+v", cmds)
	}
	a := cmds[0].cmd.Data.(daemon.ServiceApply)
	s := a.Settings
	if a.TaskID != "tsk-7" || a.State != daemon.DesiredStateRunning || a.LogUpload != daemon.LogUploadNone || s.Instances != 3 || *s.RestartDelayMs != 1500 ||
		s.RestartBackoff != "exponential" || *s.BackoffResetAfterMs != 60000 || a.Options.Env["K"] != "v" ||
		*a.Options.GracefulStopMs != 4000 || a.Options.LogMaxBytes != 2048 || a.Options.LogOnFull != "drop_old" || a.Options.Failures[0] != "exit != 0" {
		t.Fatalf("apply = %+v %+v %+v", a, a.Settings, a.Options)
	}
}

// No spec keeps the daemon's own command: nothing is required, and no
// options means none are sent.
func TestServiceApply_NoSpecNoOptions(t *testing.T) {
	sender := newSender(map[string][]string{"org-1:rnr-1": {"c-1"}})
	f := newForwarder(sender, &pubrec.Publisher{})
	f.handleServiceApply(msg.ServiceApplyCmd{OrgID: "org-1", RunnerID: "rnr-1", Service: domain.ServiceRef{TaskName: "web"}, Instances: 1, Script: json.RawMessage("null")})
	cmds := sender.sent(daemon.TypeServiceApply)
	a := cmds[0].cmd.Data.(daemon.ServiceApply)
	if len(cmds[0].cmd.Requires) != 0 || a.Spec != nil || a.Options != nil {
		t.Fatalf("sent %+v", cmds[0].cmd)
	}
	raw, _ := json.Marshal(a)
	if string(raw) != `{"taskName":"web","settings":{"instances":1},"state":"stopped","logUpload":"none"}` {
		t.Fatalf("wire = %s", raw)
	}
}

// An empty env is sent, as {}: it clears a runwisp.toml service's env.
func TestServiceApply_EmptyEnvSent(t *testing.T) {
	a := serviceApply(msg.ServiceApplyCmd{Service: domain.ServiceRef{TaskName: "web"}, Instances: 1, Env: map[string]string{}}).Data.(daemon.ServiceApply)
	raw, _ := json.Marshal(a.Options)
	if string(raw) != `{"env":{}}` {
		t.Fatalf("options = %s", raw)
	}
}

// An empty failures list is sent, as []: no instance exit counts as failed.
func TestServiceApply_EmptyFailuresSent(t *testing.T) {
	a := serviceApply(msg.ServiceApplyCmd{Service: domain.ServiceRef{TaskName: "web"}, Instances: 1, Failures: []string{}}).Data.(daemon.ServiceApply)
	raw, _ := json.Marshal(a.Options)
	if string(raw) != `{"failures":[]}` {
		t.Fatalf("options = %s", raw)
	}
}

// A stream-mode service streams its runs' logs; any other mode uploads none.
func TestServiceApply_LogUploadFollowsLogStorage(t *testing.T) {
	for mode, want := range map[domain.LogStorage]daemon.LogUpload{
		domain.LogStorageStream:  daemon.LogUploadStream,
		domain.LogStorageArchive: daemon.LogUploadNone,
		domain.LogStorageRunner:  daemon.LogUploadNone,
	} {
		a := serviceApply(msg.ServiceApplyCmd{Service: domain.ServiceRef{TaskName: "web"}, Instances: 1, LogStorage: mode}).Data.(daemon.ServiceApply)
		if a.LogUpload != want {
			t.Errorf("%s: logUpload = %s, want %s", mode, a.LogUpload, want)
		}
	}
}

func TestServiceControl_TargetsAndActions(t *testing.T) {
	sender := newSender(map[string][]string{"org-1:rnr-1": {"c-1", "c-2"}})
	sender.answer = func(c sentCommand) (json.RawMessage, error) { return okResult(nil), nil }
	f := newForwarder(sender, &pubrec.Publisher{})

	reply := msg.DaemonResultsReply{}
	if c, ok := f.serviceControl(msg.ServiceControlCmd{OrgID: "org-1", RunnerID: "rnr-1", Service: domain.ServiceRef{TaskID: "t"}, Action: "restart"}); ok {
		reply = f.fanOut("org-1", "rnr-1", "c-2", c)
	}
	if len(reply.Results) != 1 || reply.Results[0].ConnectionID != "c-2" || !reply.Results[0].OK {
		t.Fatalf("reply = %+v", reply)
	}
	if c, _ := f.serviceControl(msg.ServiceControlCmd{RunnerID: "rnr-1", Service: domain.ServiceRef{TaskID: "t"}, Action: "remove"}); c.Type != daemon.TypeServiceRemove {
		t.Fatalf("remove = %+v", c)
	}
	if _, ok := f.serviceControl(msg.ServiceControlCmd{RunnerID: "rnr-1", Service: domain.ServiceRef{TaskID: "t"}, Action: "explode"}); ok {
		t.Fatal("unknown action accepted")
	}
	if _, ok := f.serviceControl(msg.ServiceControlCmd{RunnerID: "rnr-1", Action: "stop"}); ok {
		t.Fatal("no task accepted")
	}
	if _, ok := f.serviceControl(msg.ServiceControlCmd{RunnerID: "rnr-1", Service: domain.ServiceRef{TaskID: "t", TaskName: "web"}, Action: "stop"}); ok {
		t.Fatal("a service named both ways accepted")
	}
	c, _ := f.serviceControl(msg.ServiceControlCmd{RunnerID: "rnr-1", Service: domain.ServiceRef{TaskName: "web"}, Action: "stop"})
	if d := c.Data.(daemon.ServiceControl); d.TaskName != "web" || d.TaskID != "" {
		t.Fatalf("control of a TOML service = %+v", d)
	}
}

func TestServiceAlert_Published(t *testing.T) {
	pub := &pubrec.Publisher{}
	f := newForwarder(newSender(nil), pub)
	_ = f.OnInbound(frame(daemon.TypeServiceStatus, "c-1", daemon.ServiceStatus{
		TaskID: "01HXYZ", State: daemon.ServiceStateFatal,
		Instances: []daemon.ServiceInstance{
			{Instance: 0, State: daemon.ServiceInstanceStateStopped},
			{Instance: 1, State: daemon.ServiceInstanceStateFatal, RestartCount: 5, LastExitCode: new(3)},
		},
	}))
	calls := pub.Events()
	ev, ok := calls[0].Payload.(msg.ServiceAlertEvent)
	if len(calls) != 1 || !ok || calls[0].Topic != msg.TopicServiceAlert("org-1") ||
		ev.Service != (domain.ServiceRef{TaskID: "01HXYZ"}) || ev.State != "fatal" || *ev.LastExitCode != 3 {
		t.Fatalf("published %+v", calls)
	}
}

// A full send buffer (a reconnect re-declaring many services at once) delays
// the command instead of dropping it.
func TestServiceApply_WaitsOutFullBuffer(t *testing.T) {
	sender := newSender(map[string][]string{"org-1:rnr-1": {"c-1"}})
	sender.full = 2
	clock := timex.NewFake()
	f := New(Deps{QueuePublisher: &pubrec.Publisher{}, Sender: sender, Publisher: &pubrec.Publisher{}, Logger: slog.New(slog.DiscardHandler), Clock: clock})
	done := make(chan struct{})
	go func() {
		f.handleServiceApply(msg.ServiceApplyCmd{OrgID: "org-1", RunnerID: "rnr-1", Service: domain.ServiceRef{TaskName: "web"}, Instances: 1})
		close(done)
	}()
	for {
		select {
		case <-done:
			if got := len(sender.sent(daemon.TypeServiceApply)); got != 1 {
				t.Fatalf("applies sent = %d, want 1", got)
			}
			return
		case <-time.After(time.Millisecond):
			clock.Advance(sendRetryDelay)
		}
	}
}

// A burst of service commands (a fleet's reconnect re-declaring everything)
// all reach the daemon, in order, however slowly it takes them.
func TestServiceCommands_QueuedInOrder(t *testing.T) {
	bus := eventbus.Open(slog.New(slog.DiscardHandler))
	defer bus.Close()
	sender := newSender(map[string][]string{"org-1:rnr-1": {"c-1"}})
	sender.onCommand = func() { time.Sleep(100 * time.Microsecond) }
	f := New(Deps{QueuePublisher: &pubrec.Publisher{}, Sender: sender, Publisher: &pubrec.Publisher{}, Logger: slog.New(slog.DiscardHandler)})
	if err := f.SubscribeServiceCommands(t.Context(), bus, bus); err != nil {
		t.Fatal(err)
	}
	const n = 1000
	for i := range n {
		cmd := msg.ServiceApplyCmd{OrgID: "org-1", RunnerID: "rnr-1", Service: domain.ServiceRef{TaskName: fmt.Sprint("svc-", i)}, Instances: 1}
		if err := bus.Publisher().Publish(t.Context(), msg.TopicServiceCmd("org-1", "rnr-1"), msg.ServiceCmd{Apply: &cmd}); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(10 * time.Second)
	for len(sender.sent(daemon.TypeServiceApply)) < n && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	sent := sender.sent(daemon.TypeServiceApply)
	if len(sent) != n {
		t.Fatalf("sent %d of %d applies", len(sent), n)
	}
	for i, c := range sent {
		if name := c.cmd.Data.(daemon.ServiceApply).TaskName; name != fmt.Sprint("svc-", i) {
			t.Fatalf("apply %d is %s: out of order", i, name)
		}
	}
}

// A stopped apply and the start after it reach the daemon in that order:
// the other way round, the service would end up stopped.
func TestServiceCommands_ApplyThenControlInOrder(t *testing.T) {
	bus := eventbus.Open(slog.New(slog.DiscardHandler))
	defer bus.Close()
	sender := newSender(map[string][]string{"org-1:rnr-1": {"c-1"}})
	sender.onCommand = func() { time.Sleep(100 * time.Microsecond) }
	f := New(Deps{QueuePublisher: &pubrec.Publisher{}, Sender: sender, Publisher: &pubrec.Publisher{}, Logger: slog.New(slog.DiscardHandler)})
	if err := f.SubscribeServiceCommands(t.Context(), bus, bus); err != nil {
		t.Fatal(err)
	}
	const n = 200
	topic := msg.TopicServiceCmd("org-1", "rnr-1")
	for i := range n {
		svc := domain.ServiceRef{TaskName: fmt.Sprint("svc-", i)}
		apply := msg.ServiceApplyCmd{OrgID: "org-1", RunnerID: "rnr-1", Service: svc, Instances: 1}
		start := msg.ServiceControlCmd{OrgID: "org-1", RunnerID: "rnr-1", Service: svc, Action: "start"}
		if bus.Publisher().Publish(t.Context(), topic, msg.ServiceCmd{Apply: &apply}) != nil ||
			bus.Publisher().Publish(t.Context(), topic, msg.ServiceCmd{Control: &start}) != nil {
			t.Fatal("publish failed")
		}
	}
	deadline := time.Now().Add(10 * time.Second)
	for len(sender.sent("")) < 2*n && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	sent := sender.sent("")
	if len(sent) != 2*n {
		t.Fatalf("sent %d of %d commands", len(sent), 2*n)
	}
	for i := range n {
		a, ok := sent[2*i].cmd.Data.(daemon.ServiceApply)
		c, ok2 := sent[2*i+1].cmd.Data.(daemon.ServiceControl)
		if !ok || !ok2 || a.TaskName != fmt.Sprint("svc-", i) || c.TaskName != a.TaskName || c.Action != daemon.ServiceActionStart {
			t.Fatalf("commands %d-%d out of order: %+v, %+v", 2*i, 2*i+1, sent[2*i].cmd, sent[2*i+1].cmd)
		}
	}
}

// The station's restart policy goes out in the wire's spelling; an unknown
// or empty one is left out, keeping the daemon's default.
func TestServiceApply_RestartPolicy(t *testing.T) {
	for policy, want := range map[string]daemon.RestartPolicy{
		"on-failure": daemon.RestartPolicyOnFailure, "always": daemon.RestartPolicyAlways,
		"never": daemon.RestartPolicyNever, "": "", "sometimes": "",
	} {
		c := serviceApply(msg.ServiceApplyCmd{Service: domain.ServiceRef{TaskName: "web"}, RestartPolicy: policy})
		if got := c.Data.(daemon.ServiceApply).RestartPolicy; got != want {
			t.Errorf("%q sent as %q, want %q", policy, got, want)
		}
	}
}
