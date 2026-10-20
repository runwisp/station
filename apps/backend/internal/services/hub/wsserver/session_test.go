package wsserver

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/protocol/daemon"
)

func TestServer_CommandResult(t *testing.T) {
	h := newHarness(t, admitAll(), nil)
	c, _ := h.connect(t, testHello("inst-1"))
	connID := h.onlyConn(t)

	done := make(chan error, 2)
	restart := Command{Type: daemon.TypeAgentRestart, OnResult: func(_ json.RawMessage, err error) { done <- err }}
	if _, err := h.srv.Command(connID, restart); err != nil {
		t.Fatalf("command: %v", err)
	}
	cmd := readEnv(t, c)
	if cmd.Type != daemon.TypeAgentRestart || cmd.ID == "" {
		t.Fatalf("command = %+v", cmd)
	}
	// A result for a command nobody sent is dropped.
	writeEnv(t, c, daemon.Envelope{Type: daemon.TypeResult, ReplyTo: "nobody"})
	writeEnv(t, c, daemon.Envelope{Type: daemon.TypeResult, ReplyTo: cmd.ID})
	if err := <-done; err != nil {
		t.Fatalf("result err = %v", err)
	}

	// A refusal carries the daemon's error.
	if _, err := h.srv.Command(connID, restart); err != nil {
		t.Fatalf("command: %v", err)
	}
	cmd = readEnv(t, c)
	writeEnv(t, c, daemon.Envelope{Type: daemon.TypeResult, ReplyTo: cmd.ID,
		Error: Refusal(daemon.ErrorCodeBusy, "restarting already", true)})
	refusal, ok := errors.AsType[*daemon.ErrorInfo](<-done)
	if !ok || refusal.Code != daemon.ErrorCodeBusy || !refusal.Retryable {
		t.Fatalf("refusal = %+v", refusal)
	}
}

func TestServer_CommandTimeoutAndClose(t *testing.T) {
	h := newHarness(t, admitAll(), func(c *Config) { c.WatchdogInterval = 10 * time.Millisecond })
	c, _ := h.connect(t, testHello("inst-1"))
	connID := h.onlyConn(t)

	results := make(chan error, 2)
	if _, err := h.srv.Command(connID, Command{Type: daemon.TypeAgentRestart, Timeout: 50 * time.Millisecond,
		OnResult: func(_ json.RawMessage, err error) { results <- err }}); err != nil {
		t.Fatalf("command: %v", err)
	}
	if err := <-results; !errors.Is(err, ErrCommandTimeout) {
		t.Fatalf("result err = %v, want timeout", err)
	}
	// A late result for the expired command is dropped.
	cmd := readEnv(t, c)
	writeEnv(t, c, daemon.Envelope{Type: daemon.TypeResult, ReplyTo: cmd.ID})

	if _, err := h.srv.Command(connID, Command{Type: daemon.TypeAgentRestart, Timeout: -1,
		OnResult: func(_ json.RawMessage, err error) { results <- err }}); err != nil {
		t.Fatalf("command: %v", err)
	}
	_ = c.CloseNow()
	select {
	case err := <-results:
		if !errors.Is(err, ErrConnectionClosed) {
			t.Fatalf("result err = %v, want connection closed", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no result after the connection closed")
	}
}

func TestServer_RequiresGating(t *testing.T) {
	h := newHarness(t, admitAll(), nil)
	hello := testHello("inst-1")
	hello.Features["exec.container"] = &daemon.FeatureStatus{State: daemon.FeatureStateUnavailable, Reason: "docker missing"}
	c, _ := h.connect(t, hello)
	connID := h.onlyConn(t)

	for feature, reason := range map[string]string{
		"exec.container": "docker missing",
		"exec.compose":   "this daemon version doesn't support it; upgrade runwisp on its host",
	} {
		_, err := h.srv.Command(connID, Command{Type: daemon.TypeExecutionDispatch, Requires: []string{feature}})
		var fe *FeatureError
		if !errors.As(err, &fe) || fe.Feature != feature || fe.Reason != reason {
			t.Fatalf("%s: err = %v", feature, err)
		}
	}
	if _, err := h.srv.Command(connID, Command{Type: daemon.TypeExecutionDispatch, Requires: []string{"exec.shell"}}); err != nil {
		t.Fatalf("shell: %v", err)
	}
	if env := readEnv(t, c); env.Type != daemon.TypeExecutionDispatch || len(env.Requires) != 1 || env.Requires[0] != "exec.shell" {
		t.Fatalf("sent = %+v", env)
	}
}

// Every daemon command gets a result: one the station doesn't know, one that
// requires a feature, and one the forwarder doesn't handle all get
// `unsupported`.
func TestServer_UnknownDaemonCommandUnsupported(t *testing.T) {
	h := newHarness(t, admitAll(), nil)
	c, _ := h.connect(t, testHello("inst-1"))

	for i, env := range []daemon.Envelope{
		{Type: "future:thing", ID: "c1"},
		{Type: daemon.TypeTasksSync, ID: "c2", Requires: []string{"tasks.v2"}},
		{Type: daemon.TypeUploadRequest, ID: "c3"},
	} {
		writeEnv(t, c, env)
		res := readEnv(t, c)
		if res.Type != daemon.TypeResult || res.ReplyTo != env.ID || res.Error == nil || res.Error.Code != daemon.ErrorCodeUnsupported {
			t.Fatalf("case %d: got %+v %s", i, res, res.Data)
		}
	}
	// A non-command frame of an unknown type is ignored, not answered.
	writeEnv(t, c, daemon.Envelope{Type: "future:event"})
	writeEnv(t, c, daemon.Envelope{Type: daemon.TypePing})
	if env := readEnv(t, c); env.Type != daemon.TypePong {
		t.Fatalf("got %s, want pong", env.Type)
	}
}

func update(t *testing.T, seq int64) daemon.Envelope {
	return daemon.Envelope{Type: daemon.TypeExecutionUpdate, Data: mustJSON(t, daemon.ExecutionUpdate{
		Seq: seq, ExecutionID: "ex-1", Status: daemon.ExecutionStatusRunning,
	})}
}

// Updates are acked in batches, after their hand-off, whether or not they
// applied. A failed hand-off stops the acks and closes the session.
func TestServer_AckBatching(t *testing.T) {
	h := newHarness(t, admitAll(), func(c *Config) { c.AckDelay = 100 * time.Millisecond })
	h.setHandler(func(f InboundFrame) error {
		if f.Type != daemon.TypeExecutionUpdate {
			return ErrUnhandled
		}
		var u daemon.ExecutionUpdate
		_ = json.Unmarshal(f.Data, &u)
		if u.Seq == 9 {
			return errors.New("queue down")
		}
		return nil // applied, or unapplicable: acked either way
	})
	c, _ := h.connect(t, testHello("inst-1"))

	for seq := int64(1); seq <= 3; seq++ {
		writeEnv(t, c, update(t, seq))
	}
	ack := readEnv(t, c)
	var a daemon.Ack
	_ = json.Unmarshal(ack.Data, &a)
	if ack.Type != daemon.TypeAck || a.Seq != 3 {
		t.Fatalf("ack = %+v %s, want one ack for seq 3", ack, ack.Data)
	}
	// A resend of an acked update is acked no lower.
	writeEnv(t, c, update(t, 2))
	writeEnv(t, c, update(t, 4))
	ack = readEnv(t, c)
	_ = json.Unmarshal(ack.Data, &a)
	if a.Seq != 4 {
		t.Fatalf("second ack = %d, want 4", a.Seq)
	}

	writeEnv(t, c, update(t, 9))
	gb := readGoodbye(t, c)
	if gb.Code != daemon.GoodbyeCodeOverloaded || !gb.Retry {
		t.Fatalf("goodbye = %+v", gb)
	}
}

