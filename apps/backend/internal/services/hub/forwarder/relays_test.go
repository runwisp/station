package forwarder

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/wire"
	"github.com/runwisp/station-backend/internal/protocol/daemon"
	"github.com/runwisp/station-backend/internal/testutil/pubrec"
)

// fakeAPI answers relayed requests by topic.
type fakeAPI struct {
	answer func(topic string, data []byte) (any, error)
}

func (a fakeAPI) Request(_ context.Context, topic string, data []byte, _ time.Duration) ([]byte, error) {
	reply, err := a.answer(topic, data)
	if err != nil {
		return nil, err
	}
	return wire.Encode(reply)
}

func relayForwarder(sender *fakeSender, api fakeAPI) *Forwarder {
	return New(Deps{QueuePublisher: &pubrec.Publisher{}, Sender: sender, Publisher: &pubrec.Publisher{}, Requester: api, Logger: slog.New(slog.DiscardHandler)})
}

// decodeResult decodes a reply's data into into and returns its refusal.
func decodeResult(t *testing.T, r reply, into any) *daemon.ErrorInfo {
	t.Helper()
	if into != nil {
		if err := json.Unmarshal(r.data, into); err != nil {
			t.Fatalf("decode result: %v", err)
		}
	}
	return r.failure
}

func TestTasksSync_Relayed(t *testing.T) {
	sender := newSender(nil)
	var got msg.RunnerTasksSyncRequest
	f := relayForwarder(sender, fakeAPI{answer: func(topic string, data []byte) (any, error) {
		if topic != msg.TopicReqRunnerTasksSync {
			t.Errorf("topic %s", topic)
		}
		_ = wire.Decode(data, &got)
		return msg.RunnerTasksSyncReply{Added: 1, Updated: 2, Removed: 3, Total: 4}, nil
	}})

	_ = f.OnInbound(frame(daemon.TypeTasksSync, "c-1", daemon.TasksSync{Hash: "h1", Tasks: []daemon.TaskDefinition{{
		Name: "backup", Kind: daemon.TaskKindTask,
		Spec:      json.RawMessage(`{"type":"shell","script":"true"}`),
		TimeoutMs: 60000, MaxRetries: 0, RetryDelayMs: new(1500), JitterMs: new(0),
		Options:   &daemon.RunOptions{GracefulStopMs: new(2000), LogMaxBytes: 1 << 20, Env: map[string]string{"A": "1"}},
		Schedules: []daemon.TaskSchedule{{Cron: "0 * * * *", Timezone: "UTC", Enabled: true}},
		Params:    []daemon.TaskParam{{Key: "who", Kind: "env", Type: "string", Required: true}},
	}, {
		Name: "web", Kind: daemon.TaskKindService,
		Spec:    json.RawMessage(`{"type":"shell","script":"serve"}`),
		Service: &daemon.ServiceSettings{Instances: 2, RestartDelayMs: new(500)},
		Compose: &daemon.ComposeRef{File: "compose.yml", ProjectName: "orange", Service: "web"},
	}}}))

	r := sender.waitReply(t)
	var counts daemon.TasksSyncResult
	if res := decodeResult(t, r, &counts); res != nil || r.replyTo != "d-1" || counts != (daemon.TasksSyncResult{Added: 1, Updated: 2, Removed: 3, Total: 4}) {
		t.Fatalf("reply = %s", r.data)
	}
	if got.Hash != "h1" || got.OrgID != "org-1" || got.RunnerID != "rnr-1" || len(got.Tasks) != 2 {
		t.Fatalf("request = %+v", got)
	}
	task := got.Tasks[0]
	if *task.Timeout != 60000 || task.MaxRetries != nil || *task.RetryDelay != 1500 || *task.Jitter != 0 ||
		*task.GracefulStop != 2000 || *task.LogMaxSize != 1<<20 || task.Env["A"] != "1" ||
		len(task.Schedules) != 1 || len(task.Params) != 1 || task.Params[0].Key != "who" || !task.Params[0].Required || string(task.Script) != `{"type":"shell","script":"true"}` {
		t.Fatalf("task = %+v", task)
	}
	svc := got.Tasks[1]
	if svc.Kind != "service" || *svc.Instances != 2 || *svc.RestartDelay != 500 || svc.Autostart == nil || *svc.Autostart ||
		svc.ComposeService != "web" || task.ComposeService != "" {
		t.Fatalf("service = %+v", svc)
	}
}

// A task with a spec type this station doesn't know is left out by name;
// the rest of the catalog still syncs.
func TestTasksSync_UnknownSpecTypeLeftOut(t *testing.T) {
	sender := newSender(nil)
	var got msg.RunnerTasksSyncRequest
	f := relayForwarder(sender, fakeAPI{answer: func(_ string, data []byte) (any, error) {
		_ = wire.Decode(data, &got)
		return msg.RunnerTasksSyncReply{Total: 1}, nil
	}})
	_ = f.OnInbound(frame(daemon.TypeTasksSync, "c-1", daemon.TasksSync{Hash: "h1", Tasks: []daemon.TaskDefinition{
		{Name: "new", Kind: daemon.TaskKindTask, Spec: json.RawMessage(`{"type":"wasm"}`)},
		{Name: "old", Kind: daemon.TaskKindTask, Spec: json.RawMessage(`{"type":"shell","script":"true"}`)},
	}}))
	if res := decodeResult(t, sender.waitReply(t), nil); res != nil {
		t.Fatalf("sync refused: %+v", res)
	}
	if len(got.Tasks) != 1 || got.Tasks[0].Name != "old" || len(got.LeftOut) != 1 || got.LeftOut[0] != "new" {
		t.Fatalf("request = %+v", got)
	}
}

// A task past one of the spec's bounds is left out by name, like an unknown
// spec type; one at the bound syncs.
func TestTasksSync_PastBoundLeftOut(t *testing.T) {
	sender := newSender(nil)
	var got msg.RunnerTasksSyncRequest
	f := relayForwarder(sender, fakeAPI{answer: func(_ string, data []byte) (any, error) {
		got = msg.RunnerTasksSyncRequest{}
		_ = wire.Decode(data, &got)
		return msg.RunnerTasksSyncReply{Total: 2}, nil
	}})
	spec := json.RawMessage(`{"type":"shell","script":"true"}`)
	ok := daemon.TaskDefinition{Name: "ok", Kind: daemon.TaskKindTask, Spec: spec}
	at := daemon.TaskDefinition{Name: "at", Kind: daemon.TaskKindService, Spec: spec,
		Description: strings.Repeat("d", 16<<10), Service: &daemon.ServiceSettings{Instances: 64},
		Options:   &daemon.RunOptions{Env: map[string]string{"A": strings.Repeat("v", 64<<10-1)}},
		Schedules: make([]daemon.TaskSchedule, 100)}
	_ = f.OnInbound(frame(daemon.TypeTasksSync, "c-1", daemon.TasksSync{Hash: "h", Tasks: []daemon.TaskDefinition{ok, at}}))
	if res := decodeResult(t, sender.waitReply(t), nil); res != nil || len(got.Tasks) != 2 || len(got.LeftOut) != 0 {
		t.Fatalf("at the bounds: %+v, request %+v", res, got)
	}
	for _, past := range []func(*daemon.TaskDefinition){
		func(d *daemon.TaskDefinition) { d.Description += "d" },
		func(d *daemon.TaskDefinition) { d.Service = &daemon.ServiceSettings{Instances: 65} },
		func(d *daemon.TaskDefinition) {
			d.Options = &daemon.RunOptions{Env: map[string]string{"AB": strings.Repeat("v", 64<<10-1)}}
		},
		func(d *daemon.TaskDefinition) { d.Schedules = append(d.Schedules, daemon.TaskSchedule{}) },
		func(d *daemon.TaskDefinition) {
			d.Spec = json.RawMessage(`{"type":"shell","script":"` + strings.Repeat("x", 256<<10) + `"}`)
		},
	} {
		bad := at
		past(&bad)
		_ = f.OnInbound(frame(daemon.TypeTasksSync, "c-1", daemon.TasksSync{Hash: "h", Tasks: []daemon.TaskDefinition{ok, bad}}))
		if res := decodeResult(t, sender.waitReply(t), nil); res != nil ||
			len(got.Tasks) != 1 || got.Tasks[0].Name != "ok" || len(got.LeftOut) != 1 || got.LeftOut[0] != "at" {
			t.Fatalf("past a bound: %+v, request %+v", res, got)
		}
	}
}

func TestTasksSync_RefusedAndUnavailable(t *testing.T) {
	sender := newSender(nil)
	f := relayForwarder(sender, fakeAPI{answer: func(string, []byte) (any, error) {
		return msg.RunnerTasksSyncReply{Code: "invalid", Error: "task names must be unique"}, nil
	}})
	_ = f.OnInbound(frame(daemon.TypeTasksSync, "c-1", daemon.TasksSync{Hash: "h"}))
	if res := decodeResult(t, sender.waitReply(t), nil); res == nil || res.Code != daemon.ErrorCodeInvalid || res.Retryable {
		t.Fatalf("result = %+v", res)
	}

	// No API to ask: unavailable, try again later.
	f = New(Deps{QueuePublisher: &pubrec.Publisher{}, Sender: sender, Publisher: &pubrec.Publisher{}, Logger: slog.New(slog.DiscardHandler)})
	_ = f.OnInbound(frame(daemon.TypeTasksSync, "c-1", daemon.TasksSync{Hash: "h"}))
	if res := decodeResult(t, sender.waitReply(t), nil); res == nil || res.Code != daemon.ErrorCodeUnavailable || !res.Retryable {
		t.Fatalf("result = %+v", res)
	}
}

func TestUploadRequest_Relayed(t *testing.T) {
	sender := newSender(nil)
	var got msg.LogUploadRequest
	f := relayForwarder(sender, fakeAPI{answer: func(topic string, data []byte) (any, error) {
		_ = wire.Decode(data, &got)
		return msg.LogUploadReply{Targets: []msg.LogUploadTarget{
			{Chunk: new(3), URL: "/storage/put/a?sig=x", Key: "org-1/exe-1/chunks/3"},
			{Chunk: new(4), URL: "https://bucket.test/b", Headers: map[string]string{"X-A": "1"}, Key: "org-1/exe-1/chunks/4"},
		}}, nil
	}})
	_ = f.OnInbound(frame(daemon.TypeUploadRequest, "c-1", daemon.UploadRequest{
		ExecutionID: "exe-1", Purpose: daemon.UploadPurposeLogChunk, FromChunk: 3, Count: 2}))

	var out daemon.UploadRequestResult
	if res := decodeResult(t, sender.waitReply(t), &out); res != nil || len(out.Uploads) != 2 {
		t.Fatalf("result = %+v %+v", res, out)
	}
	if got.Purpose != "log.chunk" || got.FromChunk != 3 || got.Count != 2 || got.ExecutionID != "exe-1" || got.RunnerID != "rnr-1" {
		t.Fatalf("request = %+v", got)
	}
	a, b := out.Uploads[0], out.Uploads[1]
	if a.URL != "https://station.test/storage/put/a?sig=x" || a.Method != "PUT" || a.Headers == nil || a.Chunk == nil || *a.Chunk != 3 ||
		b.Headers["X-A"] != "1" || b.URL != "https://bucket.test/b" {
		t.Fatalf("uploads = %+v", out.Uploads)
	}
}

func TestUploadRequest_UnknownPurposeUnsupported(t *testing.T) {
	sender := newSender(nil)
	f := relayForwarder(sender, fakeAPI{answer: func(string, []byte) (any, error) {
		t.Fatal("unknown purpose reached the API")
		return nil, nil
	}})
	_ = f.OnInbound(frame(daemon.TypeUploadRequest, "c-1", daemon.UploadRequest{ExecutionID: "exe-1", Purpose: "artifact"}))
	if res := decodeResult(t, sender.waitReply(t), nil); res == nil || res.Code != daemon.ErrorCodeUnsupported {
		t.Fatalf("result = %+v", res)
	}
}

// While a connection has maxRelaysPerConn relays awaiting the API, the next
// one is answered busy (retryable) at once instead of holding a goroutine.
func TestRelays_BoundedPerConnection(t *testing.T) {
	sender := newSender(nil)
	release := make(chan struct{})
	f := relayForwarder(sender, fakeAPI{answer: func(string, []byte) (any, error) {
		<-release
		return msg.LogUploadReply{}, nil
	}})
	defer close(release)
	up := daemon.UploadRequest{ExecutionID: "exe-1", Purpose: daemon.UploadPurposeLogChunk}
	for range maxRelaysPerConn + 1 {
		_ = f.OnInbound(frame(daemon.TypeUploadRequest, "c-1", up))
	}
	res := decodeResult(t, sender.waitReply(t), nil)
	if res == nil || res.Code != daemon.ErrorCodeBusy || !res.Retryable {
		t.Fatalf("result = %+v, want a retryable busy", res)
	}
}

// A value a newer daemon added becomes its safe fallback, so the task still
// syncs instead of dropping out.
func TestRunnerTask_UnknownEnumsFallBack(t *testing.T) {
	rt := runnerTask(daemon.TaskDefinition{
		Name: "t", OnOverlap: "replace", RestartPolicy: "on_success", RetryBackoff: "fibonacci", CatchUp: "smart",
		Options: &daemon.RunOptions{LogOnFull: "rotate"},
		Params:  []daemon.TaskParam{{Key: "p", Kind: "secret", Type: "date"}},
		Service: &daemon.ServiceSettings{RestartBackoff: "jitter"},
	})
	p := rt.Params[0]
	if rt.OnOverlap != "skip" || rt.RestartPolicy != "never" || rt.RetryBackoff != "exponential" || rt.CatchUp != "skip" ||
		rt.LogOnFull != "" || p.Key != "p" || p.Kind != "option" || p.Type != "string" || rt.RestartBackoff != "exponential" {
		t.Fatalf("runnerTask = %+v", rt)
	}
	if known(daemon.OverlapPolicy(""), daemon.OverlapPolicyValues, daemon.OverlapPolicySkip) != "" {
		t.Error("absent must stay absent")
	}
}
