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
	hello.Features["exec.http"] = &daemon.FeatureStatus{State: daemon.FeatureStateDisabled, Reason: "RUNWISP_ALLOW"}
	c, _ := h.connect(t, hello)
	connID := h.onlyConn(t)

	// Unavailable or unknown is unsupported; disabled by local policy is
	// forbidden.
	for feature, want := range map[string]FeatureError{
		"exec.container": {Reason: "docker missing", Code: daemon.ErrorCodeUnsupported},
		"exec.compose":   {Reason: "this daemon version doesn't support it; upgrade runwisp on its host", Code: daemon.ErrorCodeUnsupported},
		"exec.http":      {Reason: "RUNWISP_ALLOW", Code: daemon.ErrorCodeForbidden},
	} {
		_, err := h.srv.Command(connID, Command{Type: daemon.TypeExecutionDispatch, Requires: []string{feature}})
		var fe *FeatureError
		if !errors.As(err, &fe) || fe.Feature != feature || fe.Reason != want.Reason || fe.Code != want.Code {
			t.Fatalf("%s: err = %v (%+v)", feature, err, fe)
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

// An update queued for the state writer is acked only once applied, and only
// as part of a run of done updates in arrival order. A failed apply closes
// the session so the daemon resends.
func TestServer_AckWaitsForApply(t *testing.T) {
	h := newHarness(t, admitAll(), func(c *Config) { c.AckDelay = 20 * time.Millisecond })
	h.setHandler(func(f InboundFrame) error {
		if f.Type != daemon.TypeExecutionUpdate {
			return ErrUnhandled
		}
		return ErrAwaitApply
	})
	c, welcome := h.connect(t, testHello("inst-1"))
	connID := welcome.ConnectionID

	for seq := int64(1); seq <= 3; seq++ {
		writeEnv(t, c, update(t, seq))
	}
	// Wait until all three are recorded before completing them.
	waitFor(t, time.Second, func() bool {
		conn := h.srv.lookup(connID)
		if conn == nil {
			return false
		}
		conn.acks.mu.Lock()
		defer conn.acks.mu.Unlock()
		return len(conn.acks.waiting) == 3
	})
	h.srv.ReportDone("org-1", connID, 2, false) // 1 is still pending: no ack yet
	h.srv.ReportDone("org-1", connID, 1, false)
	var a daemon.Ack
	ack := readEnv(t, c)
	_ = json.Unmarshal(ack.Data, &a)
	if ack.Type != daemon.TypeAck || a.Seq != 2 {
		t.Fatalf("ack = %+v %s, want seq 2", ack, ack.Data)
	}
	h.srv.ReportDone("org-1", connID, 3, true)
	if gb := readGoodbye(t, c); gb.Code != daemon.GoodbyeCodeOverloaded || !gb.Retry {
		t.Fatalf("goodbye = %+v", gb)
	}
}

func TestServer_PingStatsAndAgentUpdate(t *testing.T) {
	h := newHarness(t, admitAll(), nil)
	c, _ := h.connect(t, testHello("inst-1"))

	writeEnv(t, c, daemon.Envelope{Type: daemon.TypePing})
	if env := readEnv(t, c); env.Type != daemon.TypePong {
		t.Fatalf("got %s, want pong", env.Type)
	}
	writeEnv(t, c, daemon.Envelope{Type: daemon.TypeAgentStats, Data: mustJSON(t, daemon.AgentStats{
		Host:   &daemon.HostStats{Load1: new(2.0), MemTotalBytes: 1 << 30, CpuCores: 8},
		Daemon: &daemon.DaemonStats{UptimeMs: 93_784_000},
	})})
	writeEnv(t, c, daemon.Envelope{Type: daemon.TypeAgentUpdate, Data: mustJSON(t, daemon.AgentUpdate{
		Features: map[string]*daemon.FeatureStatus{"exec.shell": {State: daemon.FeatureStateAvailable}, "agent.restart": {State: daemon.FeatureStateAvailable}},
	})})
	var stats []domain.SystemStats
	waitFor(t, time.Second, func() bool {
		stats, _ = h.reg.ListSystemStats(context.Background(), "org-1", "rnr-1")
		return len(stats) == 1
	})
	if st := stats[0]; st.Uptime != "1d 2h" || st.CPUCores != 8 || st.CPUUsage != 25 || st.Version != "1.13.0" || st.Host != "box" {
		t.Fatalf("stats = %+v", st)
	}
	// agent:update republishes the live record with the new features.
	waitFor(t, time.Second, func() bool {
		live := h.reg.live()
		if len(live) != 1 {
			return false
		}
		ok, _ := live[0].Feature(domain.FeatureAgentRestart)
		return ok
	})
}

// A daemon silent past the heartbeat timeout is closed.
func TestServer_SilentDaemonClosed(t *testing.T) {
	h := newHarness(t, admitAll(), func(c *Config) {
		c.WatchdogInterval = 10 * time.Millisecond
		c.Session.HeartbeatTimeout = 100 * time.Millisecond
	})
	c, _ := h.connect(t, testHello("inst-1"))
	// Pings keep it open past several timeouts.
	for range 4 {
		writeEnv(t, c, daemon.Envelope{Type: daemon.TypePing})
		time.Sleep(50 * time.Millisecond)
	}
	h.reg.read(func() {
		if len(h.reg.reasons) != 0 {
			t.Fatalf("a pinging daemon was closed")
		}
	})
	waitFor(t, 2*time.Second, func() bool {
		var ok bool
		h.reg.read(func() { ok = len(h.reg.reasons) == 1 && h.reg.reasons[0] == "ping-timeout" })
		return ok
	})
}

func TestServer_StreamFramesReachTheirCommand(t *testing.T) {
	h := newHarness(t, admitAll(), nil)
	c, _ := h.connect(t, testHello("inst-1"))
	connID := h.onlyConn(t)

	frames := make(chan string, 4)
	done := make(chan error, 1)
	if _, err := h.srv.Command(connID, Command{
		Type:     daemon.TypeLogSubscribe,
		Timeout:  -1,
		OnFrame:  func(typ string, _ json.RawMessage) { frames <- typ },
		OnResult: func(_ json.RawMessage, err error) { done <- err },
	}); err != nil {
		t.Fatalf("command: %v", err)
	}
	cmd := readEnv(t, c)
	writeEnv(t, c, daemon.Envelope{Type: daemon.TypeLogLines, ReplyTo: cmd.ID, Data: mustJSON(t, daemon.LogLines{})})
	writeEnv(t, c, daemon.Envelope{Type: daemon.TypeResult, ReplyTo: cmd.ID})
	if err := <-done; err != nil {
		t.Fatalf("result err = %v", err)
	}
	if got := <-frames; got != daemon.TypeLogLines {
		t.Fatalf("frame = %s", got)
	}
	// After the result, stream frames for it are dropped.
	writeEnv(t, c, daemon.Envelope{Type: daemon.TypeLogLines, ReplyTo: cmd.ID, Data: mustJSON(t, daemon.LogLines{})})
	writeEnv(t, c, daemon.Envelope{Type: daemon.TypePing})
	_ = readEnv(t, c)
	select {
	case typ := <-frames:
		t.Fatalf("frame after the result: %s", typ)
	default:
	}
}

// A socket outlives no runner token: when the token it authenticated with
// expires, the daemon is told so and the socket closes, pings or not.
func TestServer_ExpiredTokenClosed(t *testing.T) {
	api := &fakeAPI{auth: func(msg.RunnerAuthRequest) (msg.RunnerAuthReply, error) {
		return msg.RunnerAuthReply{Authorized: true, OrgID: "org-1", RunnerID: "rnr-1", ExpiresAt: time.Now().Add(150 * time.Millisecond)}, nil
	}}
	h := newHarness(t, api, func(c *Config) { c.WatchdogInterval = 10 * time.Millisecond })
	c, _ := h.connect(t, testHello("inst-1"))
	if gb := readGoodbye(t, c); gb.Code != daemon.GoodbyeCodeUnauthorized {
		t.Fatalf("goodbye = %+v, want unauthorized", gb)
	}
	waitFor(t, 2*time.Second, func() bool {
		var ok bool
		h.reg.read(func() { ok = len(h.reg.reasons) == 1 && h.reg.reasons[0] == "token-expired" })
		return ok
	})
}

// Welcome names the runner, so the daemon can link to its page here.
func TestServer_WelcomeNamesTheRunner(t *testing.T) {
	h := newHarness(t, admitAll(), nil)
	_, welcome := h.connect(t, testHello("inst-1"))
	if welcome.RunnerID != "rnr-1" {
		t.Fatalf("welcome.runnerId = %q, want rnr-1", welcome.RunnerID)
	}
}
