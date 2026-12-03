package router

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/runwisp/station-backend/internal/domain"

	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/platform/wire"
	"github.com/runwisp/station-backend/internal/protocol/daemon"
	"github.com/runwisp/station-backend/internal/services/hub/wsserver"
)

type sent struct {
	connID string
	cmd    wsserver.Command
}

// fakeSender records commands and gates Requires on granted features.
type fakeSender struct {
	mu       sync.Mutex
	sent     []sent
	byRunner map[string][]string // "{orgID}|{runnerID}" -> connection IDs, newest first
	features map[string]bool     // granted to every connection
	installs map[string]string   // fingerprint -> its newest connection
	sendErr  error
}

func newFakeSender() *fakeSender {
	return &fakeSender{byRunner: map[string][]string{}, features: map[string]bool{"exec.shell": true}}
}

func (s *fakeSender) addRunner(orgID, runnerID, connectionID string) {
	k := orgID + "|" + runnerID
	s.byRunner[k] = append(s.byRunner[k], connectionID)
}

func (s *fakeSender) Command(connID string, c wsserver.Command) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range c.Requires {
		if !s.features[f] {
			return "", &wsserver.FeatureError{Feature: f, Reason: "docker missing", Code: daemon.ErrorCodeUnsupported}
		}
	}
	if s.sendErr != nil {
		return "", s.sendErr
	}
	s.sent = append(s.sent, sent{connID, c})
	return "id", nil
}

func (s *fakeSender) Send(string, string, any) error                     { return nil }
func (s *fakeSender) Reply(string, string, any, *daemon.ErrorInfo) error { return nil }
func (s *fakeSender) RunnerConns(orgID, runnerID string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.byRunner[orgID+"|"+runnerID]
}
func (s *fakeSender) FingerprintConn(_, _, fingerprint string) (string, bool) {
	id, ok := s.installs[fingerprint]
	return id, ok
}
func (s *fakeSender) AbsoluteURL(_, u string) string { return u }

func (s *fakeSender) only(t *testing.T) sent {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.sent) != 1 {
		t.Fatalf("sent %d commands, want 1", len(s.sent))
	}
	return s.sent[0]
}

type recPublisher struct {
	mu     sync.Mutex
	topics []string
	events []any
}

func (p *recPublisher) Publish(_ context.Context, topic string, ev any) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.topics = append(p.topics, topic)
	p.events = append(p.events, ev)
	return nil
}

func newRouterForTest(sender wsserver.Sender) (*Router, *recPublisher) {
	pub := &recPublisher{}
	return New(nil, sender, pub, 30*time.Second, slog.Default(), nil), pub
}

func dispatchCmd() msg.ExecutionDispatchCmd {
	return msg.ExecutionDispatchCmd{
		OrgID: "org-1", RunnerID: "rnr-1", ExecutionID: "exe-1", TaskID: "t-1", TaskName: "build",
		Priority: 5, Attempt: 2, InputValues: map[string]string{"k": "v"},
		Script:  json.RawMessage(`{"type":"shell","script":"echo hi"}`),
		Timeout: new(30000), GracefulStop: new(4000), LogOnFull: "kill", LogStorage: domain.LogStorageStream,
	}
}

func encode(t *testing.T, v any) []byte {
	t.Helper()
	data, err := wire.Encode(v)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestDispatch_Command(t *testing.T) {
	sender := newFakeSender()
	sender.addRunner("org-1", "rnr-1", "c-1")
	r, _ := newRouterForTest(sender)

	if err := r.dispatchBytes(encode(t, dispatchCmd())); err != nil {
		t.Fatal(err)
	}
	s := sender.only(t)
	d := s.cmd.Data.(daemon.ExecutionDispatch)
	if s.connID != "c-1" || s.cmd.Type != daemon.TypeExecutionDispatch || s.cmd.Requires[0] != "exec.shell" ||
		d.ExecutionID != "exe-1" || d.TaskID != "t-1" ||
		*d.TimeoutMs != 30000 || d.Inputs["k"] != "v" || d.LogUpload != daemon.LogUploadStream ||
		*d.Options.GracefulStopMs != 4000 || d.Options.LogOnFull != "kill" {
		t.Fatalf("dispatch = %+v %+v", s.cmd, d)
	}
	raw, _ := json.Marshal(buildDispatch(msg.ExecutionDispatchCmd{ExecutionID: "e", Script: json.RawMessage(`{"type":"config"}`)}))
	if string(raw) != `{"executionId":"e","taskId":"","spec":{"type":"config"},"inputs":{},"logUpload":"archive"}` {
		t.Fatalf("minimal dispatch wire = %s", raw)
	}
}

// failures: [] (nothing fails) survives the bus and reaches the daemon as [],
// while nil (the default policy) sends no options at all.
func TestDispatch_FailuresEmptyVersusDefault(t *testing.T) {
	for _, tc := range []struct {
		failures []string
		want     string
	}{
		{nil, `null`},
		{[]string{}, `{"failures":[]}`},
	} {
		sender := newFakeSender()
		sender.addRunner("org-1", "rnr-1", "c-1")
		r, _ := newRouterForTest(sender)
		cmd := dispatchCmd()
		cmd.GracefulStop, cmd.LogOnFull, cmd.Failures = nil, "", tc.failures
		if err := r.dispatchBytes(encode(t, cmd)); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(sender.only(t).cmd.Data.(daemon.ExecutionDispatch).Options)
		if string(raw) != tc.want {
			t.Errorf("failures %#v: options = %s, want %s", tc.failures, raw, tc.want)
		}
	}
}

func TestDispatch_ResultOutcomes(t *testing.T) {
	sender := newFakeSender()
	sender.addRunner("org-1", "rnr-1", "c-1")
	r, pub := newRouterForTest(sender)
	_ = r.dispatchBytes(encode(t, dispatchCmd()))
	onResult := sender.only(t).cmd.OnResult

	onResult(nil, nil)
	if ev, ok := pub.events[0].(msg.ExecutionUpdateEvent); !ok || !ev.DaemonAck || ev.RunnerID != "rnr-1" ||
		pub.topics[0] != msg.TopicExecutionUpdate("org-1", "exe-1") {
		t.Fatalf("ok published %v %+v", pub.topics, pub.events)
	}

	cases := []struct {
		info  daemon.ErrorInfo
		fatal bool
	}{
		{daemon.ErrorInfo{Code: daemon.ErrorCodeBusy, Message: "full"}, false},
		{daemon.ErrorInfo{Code: daemon.ErrorCodeUnavailable, Message: "docker down", Retryable: true}, false},
		{daemon.ErrorInfo{Code: daemon.ErrorCodeNotFound, Message: "no such task"}, true},
	}
	for i, tc := range cases {
		onResult(nil, &tc.info)
		ev := pub.events[i+1].(msg.ExecutionDiagnosticEvent)
		if ev.Fatal != tc.fatal || ev.Code != string(tc.info.Code) || ev.Message != tc.info.Message || ev.ConnectionID != "c-1" {
			t.Errorf("%s: diagnostic %+v", tc.info.Code, ev)
		}
	}
	// No answer is left to the ack deadline.
	onResult(nil, wsserver.ErrCommandTimeout)
	if len(pub.events) != len(cases)+1 {
		t.Fatalf("published on timeout: %+v", pub.events)
	}
}

// A daemon without the spec's feature fails the execution up front: a
// redelivery would be refused the same way.
func TestDispatch_MissingFeatureFails(t *testing.T) {
	sender := newFakeSender()
	sender.addRunner("org-1", "rnr-1", "c-1")
	r, pub := newRouterForTest(sender)
	cmd := dispatchCmd()
	cmd.Script = json.RawMessage(`{"type":"container","image":"alpine"}`)
	if err := r.dispatchBytes(encode(t, cmd)); err != nil {
		t.Fatalf("missing feature must ack: %v", err)
	}
	ev := pub.events[0].(msg.ExecutionDiagnosticEvent)
	if !ev.Fatal || ev.Code != "unsupported" || ev.ExecutionID != "exe-1" {
		t.Fatalf("diagnostic = %+v", ev)
	}
}

func TestDispatch_NamedConnection(t *testing.T) {
	sender := newFakeSender()
	sender.addRunner("org-1", "rnr-1", "c-new")
	sender.addRunner("org-1", "rnr-1", "c-old")
	r, _ := newRouterForTest(sender)
	cmd := dispatchCmd()
	cmd.ConnectionID = "c-old"
	_ = r.dispatchBytes(encode(t, cmd))
	if s := sender.only(t); s.connID != "c-old" {
		t.Fatalf("sent to %s", s.connID)
	}
}

func TestDispatch_StaleConnectionDropped(t *testing.T) {
	sender := newFakeSender()
	sender.addRunner("org-1", "rnr-1", "c-new")
	r, _ := newRouterForTest(sender)
	cmd := dispatchCmd()
	cmd.ConnectionID = "c-gone"
	if err := r.dispatchBytes(encode(t, cmd)); err != nil {
		t.Fatalf("stale connection must ack: %v", err)
	}
	if len(sender.sent) != 0 {
		t.Fatal("dispatch reached another daemon")
	}
}

func TestDispatch_NotConnectedOrBufferFullNAKs(t *testing.T) {
	r, _ := newRouterForTest(newFakeSender())
	if err := r.dispatchBytes(encode(t, dispatchCmd())); err == nil {
		t.Fatal("offline runner must NAK")
	}
	sender := newFakeSender()
	sender.addRunner("org-1", "rnr-1", "c-1")
	sender.sendErr = wsserver.ErrSendBufferFull
	r, _ = newRouterForTest(sender)
	if err := r.dispatchBytes(encode(t, dispatchCmd())); err == nil {
		t.Fatal("full buffer must NAK")
	}
}

func TestMalformedAckAndDrop(t *testing.T) {
	r, _ := newRouterForTest(newFakeSender())
	if err := r.dispatchBytes([]byte("garbage")); err != nil {
		t.Fatal(err)
	}
	if err := r.stopBytes([]byte("garbage")); err != nil {
		t.Fatal(err)
	}
}

func TestStop_CommandAndResult(t *testing.T) {
	sender := newFakeSender()
	sender.addRunner("org-1", "rnr-1", "c-1")
	r, pub := newRouterForTest(sender)
	stop := msg.ExecutionStopCmd{OrgID: "org-1", RunnerID: "rnr-1", ExecutionID: "exe-1", Reason: "user", ConnectionID: "c-1"}
	if err := r.stopBytes(encode(t, stop)); err != nil {
		t.Fatal(err)
	}
	s := sender.only(t)
	if d := s.cmd.Data.(daemon.ExecutionStop); s.cmd.Type != daemon.TypeExecutionStop || d.ExecutionID != "exe-1" {
		t.Fatalf("stop = %+v", s.cmd)
	}
	s.cmd.OnResult(nil, nil)
	s.cmd.OnResult(nil, &daemon.ErrorInfo{Code: daemon.ErrorCodeBusy})
	s.cmd.OnResult(nil, &daemon.ErrorInfo{Code: daemon.ErrorCodeNotFound})
	if len(pub.events) != 2 || pub.events[0].(msg.ExecutionDiagnosticEvent).Fatal || !pub.events[1].(msg.ExecutionDiagnosticEvent).Fatal {
		t.Fatalf("published %+v", pub.events)
	}
}

// A stop the daemon refused as retryable (it raced the dispatch) goes back
// on the queue after a backoff, until the stop deadline; one with no
// deadline, or none left, is not retried.
func TestStop_RetryableRefusalRetried(t *testing.T) {
	sender := newFakeSender()
	sender.addRunner("org-1", "rnr-1", "c-1")
	r, pub := newRouterForTest(sender)
	clk := timex.NewFake()
	r.clock = clk
	stops := func() (out []msg.ExecutionStopCmd) {
		pub.mu.Lock()
		defer pub.mu.Unlock()
		for i, topic := range pub.topics {
			if topic == msg.TopicExecutionStop {
				out = append(out, pub.events[i].(msg.ExecutionStopCmd))
			}
		}
		return out
	}
	stop := msg.ExecutionStopCmd{OrgID: "org-1", RunnerID: "rnr-1", ExecutionID: "exe-1", ConnectionID: "c-1",
		Deadline: clk.Now().Add(time.Minute)}
	r.stopResult(stop, "c-1", true, &daemon.ErrorInfo{Code: daemon.ErrorCodeUnavailable, Retryable: true})
	for _, cmd := range []msg.ExecutionStopCmd{
		{OrgID: "org-1", ExecutionID: "exe-2"},                                           // no deadline
		{OrgID: "org-1", ExecutionID: "exe-3", Deadline: clk.Now().Add(time.Second / 2)}, // none left
	} {
		r.stopResult(cmd, "c-1", true, &daemon.ErrorInfo{Code: daemon.ErrorCodeBusy})
	}
	r.stopResult(stop, "c-1", true, &daemon.ErrorInfo{Code: daemon.ErrorCodeInvalid}) // final
	time.Sleep(10 * time.Millisecond)
	if got := stops(); len(got) != 0 {
		t.Fatalf("retried before the backoff: %+v", got)
	}

	clk.Advance(time.Second)
	deadline := time.Now().Add(time.Second)
	for len(stops()) == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(10 * time.Millisecond)
	if got := stops(); len(got) != 1 || got[0].Attempt != 1 || got[0].ExecutionID != "exe-1" {
		t.Fatalf("retried %+v, want the first stop once with attempt 1", got)
	}
}

func TestStop_NotConnectedOrBufferFullNAKs(t *testing.T) {
	r, _ := newRouterForTest(newFakeSender())
	if err := r.stopBytes(encode(t, msg.ExecutionStopCmd{OrgID: "org-1", RunnerID: "rnr-1", ExecutionID: "exe-1"})); err == nil {
		t.Fatal("offline runner must NAK")
	}
	sender := newFakeSender()
	sender.addRunner("org-1", "rnr-1", "c-1")
	sender.sendErr = wsserver.ErrSendBufferFull
	r, _ = newRouterForTest(sender)
	if err := r.stopBytes(encode(t, msg.ExecutionStopCmd{OrgID: "org-1", RunnerID: "rnr-1", ExecutionID: "exe-1"})); err == nil {
		t.Fatal("full buffer must NAK")
	}
}

func TestStopTarget(t *testing.T) {
	sender := newFakeSender()
	sender.installs = map[string]string{"fp-a": "c-a2"}
	r, _ := newRouterForTest(sender)
	cases := []struct {
		named, fingerprint string
		conns              []string
		want               string
		owner              bool
	}{
		{"c-old", "", []string{"c-new", "c-old"}, "c-old", true},
		{"", "", []string{"c-new", "c-old"}, "c-new", false},
		{"c-gone", "", []string{"c-only"}, "c-only", false},
		{"c-gone", "", []string{"c-a", "c-b"}, "", false},
		{"c-gone", "fp-a", []string{"c-a2", "c-b"}, "c-a2", true},
		{"c-gone", "fp-gone", []string{"c-only"}, "", false},
	}
	for _, tc := range cases {
		got, owner := r.stopTarget(msg.ExecutionStopCmd{ConnectionID: tc.named, Fingerprint: tc.fingerprint}, tc.conns)
		if got != tc.want || owner != tc.owner {
			t.Errorf("%q/%q in %v: %q %v", tc.named, tc.fingerprint, tc.conns, got, owner)
		}
	}
}

// A stop for a run whose install is away waits for it rather than going to
// another install of the runner; a guessed connection's not_found isn't final.
func TestStop_OtherInstallNotFinal(t *testing.T) {
	sender := newFakeSender()
	sender.addRunner("org-1", "rnr-1", "c-other")
	r, pub := newRouterForTest(sender)
	stop := msg.ExecutionStopCmd{OrgID: "org-1", RunnerID: "rnr-1", ExecutionID: "exe-1", ConnectionID: "c-gone", Fingerprint: "fp-a"}
	if err := r.stopBytes(encode(t, stop)); err == nil || len(sender.sent) != 0 {
		t.Fatalf("stop for an absent install: err %v, sent %d; want a NAK and nothing sent", err, len(sender.sent))
	}
	stop.Fingerprint = ""
	if err := r.stopBytes(encode(t, stop)); err != nil {
		t.Fatal(err)
	}
	sender.only(t).cmd.OnResult(nil, &daemon.ErrorInfo{Code: daemon.ErrorCodeNotFound})
	if len(pub.events) != 1 || pub.events[0].(msg.ExecutionDiagnosticEvent).Fatal {
		t.Fatalf("published %+v, want one non-fatal diagnostic", pub.events)
	}
}

// A daemon's refusal text is clipped before it is logged and stored: a frame
// can carry megabytes, written again on every retry.
func TestDiagnoseClipsDaemonText(t *testing.T) {
	r, pub := newRouterForTest(newFakeSender())
	r.diagnose("org-1", "rnr-1", "c-1", "exe-1", strings.Repeat("c", 500), strings.Repeat("é", 4000), false)
	ev := pub.events[0].(msg.ExecutionDiagnosticEvent)
	if len(ev.Message) > maxDiagnosticBytes || !utf8.ValidString(ev.Message) || len(ev.Code) > 64 {
		t.Fatalf("message %d bytes (valid UTF-8 %v), code %d bytes", len(ev.Message), utf8.ValidString(ev.Message), len(ev.Code))
	}
}

func TestLogUpload(t *testing.T) {
	for s, want := range map[domain.LogStorage]daemon.LogUpload{
		domain.LogStorageStream:  daemon.LogUploadStream,
		domain.LogStorageArchive: daemon.LogUploadArchive,
		domain.LogStorageRunner:  daemon.LogUploadNone,
		"":                       daemon.LogUploadArchive,
	} {
		if got := logUpload(s); got != want {
			t.Errorf("logUpload(%q) = %q, want %q", s, got, want)
		}
	}
}
