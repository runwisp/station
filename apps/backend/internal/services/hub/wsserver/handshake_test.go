package wsserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/runwisp/station-backend/internal/auth/runnerpsk"
	"github.com/runwisp/station-backend/internal/auth/runnertoken"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/protocol/daemon"
)

// A client that doesn't offer runwisp.v1 is closed before authentication.
func TestServer_NoSubprotocolRejected(t *testing.T) {
	h := newHarness(t, admitAll(), nil)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, h.url(), &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer " + h.token}},
	})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.CloseNow()
	if _, _, err := c.Read(ctx); websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
		t.Fatalf("close = %v, want policy violation", err)
	}
	if n := len(h.api.authAsked); n != 0 {
		t.Fatalf("client without the subprotocol reached auth %d times", n)
	}
}

func TestServer_HelloWelcome(t *testing.T) {
	h := newHarness(t, admitAll(), func(c *Config) {
		c.Session = Session{HeartbeatInterval: 10 * time.Second, HeartbeatTimeout: 30 * time.Second, StatsInterval: time.Minute, MaxFrameBytes: 1 << 20}
	})
	hello := testHello("inst-1")
	hello.Features["exec.container"] = &daemon.FeatureStatus{State: daemon.FeatureStateUnavailable, Reason: "docker missing"}
	hello.Executions = []daemon.InventoryEntry{{ExecutionID: "ex-1"}}
	_, w := h.connect(t, hello)

	if w.ConnectionID == "" || w.Heartbeat == nil || w.Heartbeat.IntervalMs != 10_000 || w.Heartbeat.TimeoutMs != 30_000 ||
		w.StatsIntervalMs != 60_000 || w.MaxFrameBytes != 1<<20 || w.Features == nil || w.TasksSync != daemon.TasksSyncModeFull {
		t.Fatalf("welcome = %+v", w)
	}
	if got := h.api.authAsked[0]; got.OrgID != "org-1" || got.TokenHash != runnertoken.Hash(h.token) || len(got.Shared) != 32 || len(got.Transcript) != 32 {
		t.Fatalf("auth request = %+v", got)
	}
	var reg domain.RunnerConnection
	reg, _, _ = h.reg.Get(context.Background(), "org-1", "rnr-1", w.ConnectionID)
	if reg.ID != w.ConnectionID || reg.OrgID != "org-1" || reg.RunnerID != "rnr-1" || *reg.Fingerprint != "inst-1" ||
		*reg.AgentVersion != "1.13.0" || reg.ConcurrencyLimit != nil || !reg.Capabilities.Shell.Available {
		t.Fatalf("registered = %+v", reg)
	}
	if ok, reason := reg.Feature("exec.container"); ok || reason != "docker missing" {
		t.Fatalf("container feature = %v %q", ok, reason)
	}
	if ok, _ := reg.Feature("exec.compose"); ok {
		t.Fatal("an absent feature must not be usable")
	}
	// The hello's inventory reaches the forwarder before welcome.
	hellos := h.frames(daemon.TypeHello)
	if len(hellos) != 1 || hellos[0].ConnectionID != w.ConnectionID || len(hellos[0].Data) == 0 {
		t.Fatalf("forwarded hellos = %+v", hellos)
	}
}

func TestServer_TasksSync(t *testing.T) {
	api := admitAll()
	api.knownHash = "sha256:abc"
	h := newHarness(t, api, nil)

	hello := testHello("inst-1")
	hello.TasksHash = "sha256:abc"
	if _, w := h.connect(t, hello); w.TasksSync != daemon.TasksSyncModeNone {
		t.Fatal("matching hash: tasksSync != none")
	}
	hello = testHello("inst-2")
	hello.TasksHash = "sha256:other"
	if _, w := h.connect(t, hello); w.TasksSync != daemon.TasksSyncModeFull {
		t.Fatal("unknown hash: tasksSync != full")
	}
	hello = testHello("inst-3")
	if _, w := h.connect(t, hello); w.TasksSync != daemon.TasksSyncModeFull {
		t.Fatal("no hash: tasksSync != full")
	}
}

func TestServer_AuthRefusals(t *testing.T) {
	cases := []struct {
		name  string
		reply msg.RunnerAuthReply
		err   error
		code  daemon.GoodbyeCode
		retry bool
		after int
	}{
		{"bad token", msg.RunnerAuthReply{Reason: "revoked"}, nil, daemon.GoodbyeCodeUnauthorized, false, 0},
		{"auth down", msg.RunnerAuthReply{}, errors.New("no responders"), daemon.GoodbyeCodeOverloaded, true, overloadedRetryAfter},
		{"internal", msg.RunnerAuthReply{Reason: "internal_error"}, nil, daemon.GoodbyeCodeOverloaded, true, overloadedRetryAfter},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, &fakeAPI{auth: func(msg.RunnerAuthRequest) (msg.RunnerAuthReply, error) {
				return tc.reply, tc.err
			}}, nil)
			// Refused right after auth:proof, before any hello.
			gb := readGoodbye(t, h.dial(t))
			if gb.Code != tc.code || gb.Retry != tc.retry || gb.RetryAfterMs != tc.after {
				t.Fatalf("goodbye = %+v", gb)
			}
			if n := len(h.reg.live()); n != 0 {
				t.Fatalf("refused daemon registered %d times", n)
			}
		})
	}
}

func TestServer_FirstFrameMustBeHello(t *testing.T) {
	h := newHarness(t, admitAll(), nil)
	c := h.dial(t)
	writeEnv(t, c, daemon.Envelope{Type: daemon.TypePing})
	if gb := readGoodbye(t, c); gb.Code != daemon.GoodbyeCodeProtocolError || !gb.Retry || gb.RetryAfterMs != longRetryAfter {
		t.Fatalf("goodbye = %+v", gb)
	}

	// No hello at all: closed once the hello timeout passes (the timed-out
	// read takes the socket with it, so there is no goodbye).
	c = h.dial(t)
	if _, err := tryReadEnv(c, 3*time.Second); err == nil {
		t.Fatal("a daemon that never says hello stays connected")
	}
}

// A daemon older than MinDaemonVersion, or with no usable version, is told
// unsupported_protocol and not to come back; a dev build gets in.
func TestServer_OldDaemonRefused(t *testing.T) {
	h := newHarness(t, admitAll(), nil)
	for _, v := range []string{"1.11.0", "v1.11.9", "1.12.0", "1.13.0-rc.1", "", "dev"} {
		hello := testHello("inst-" + v)
		hello.Agent.Version = v
		c := h.dial(t)
		writeEnv(t, c, daemon.Envelope{Type: daemon.TypeHello, Data: mustJSON(t, hello)})
		if gb := readGoodbye(t, c); gb.Code != daemon.GoodbyeCodeUnsupportedProtocol || gb.Retry {
			t.Fatalf("version %q: goodbye = %+v", v, gb)
		}
	}
	for _, v := range []string{"1.13.0", "v1.13.2", "2.0.0", devDaemonVersion} {
		hello := testHello("inst-ok-" + v)
		hello.Agent.Version = v
		h.connect(t, hello)
	}
	noAgent := testHello("inst-none")
	noAgent.Agent = nil
	c := h.dial(t)
	writeEnv(t, c, daemon.Envelope{Type: daemon.TypeHello, Data: mustJSON(t, noAgent)})
	if gb := readGoodbye(t, c); gb.Code != daemon.GoodbyeCodeUnsupportedProtocol {
		t.Fatalf("no agent: goodbye = %+v", gb)
	}
}

// A hello with an oversized install id or catalog hash, or more agent info and features
// than a connection keeps, is refused before it is authenticated.
func TestServer_OversizedHelloRefused(t *testing.T) {
	h := newHarness(t, admitAll(), nil)
	long := testHello(strings.Repeat("i", maxInstallIDLen+1))
	padded := testHello("inst-1")
	padded.Features["pad"] = &daemon.FeatureStatus{Reason: strings.Repeat("x", maxIdentityBytes)}
	hashed := testHello("inst-2")
	hashed.TasksHash = strings.Repeat("h", maxInstallIDLen+1)
	for _, hello := range []daemon.Hello{long, padded, hashed} {
		c := h.dial(t)
		data, _ := json.Marshal(hello)
		writeEnv(t, c, daemon.Envelope{Type: daemon.TypeHello, Data: data})
		// Refused for what it says: the same hello would be refused again.
		if gb := readGoodbye(t, c); gb.Code != daemon.GoodbyeCodeProtocolError || !gb.Retry || gb.RetryAfterMs != longRetryAfter {
			t.Fatalf("goodbye = %+v", gb)
		}
	}
}

// A runner at its connection cap is told limit_reached, to come back only
// after a long, spread-out wait.
func TestServer_ConnectionCapLimitReached(t *testing.T) {
	h := newHarness(t, admitAll(), nil)
	for i := range maxConnsPerRunner {
		inst := fmt.Sprint("i-", i)
		h.srv.add(&WSConn{ID: fmt.Sprint("c-", i), OrgID: "org-1", RunnerID: "rnr-1", Fingerprint: &inst, send: make(chan []byte, 1)})
	}
	c := h.dial(t)
	writeEnv(t, c, daemon.Envelope{Type: daemon.TypeHello, Data: mustJSON(t, testHello("inst-new"))})
	if gb := readGoodbye(t, c); gb.Code != daemon.GoodbyeCodeLimitReached || !gb.Retry || !gb.RetrySpread || gb.RetryAfterMs != longRetryAfter {
		t.Fatalf("goodbye = %+v", gb)
	}
}

// A daemon from before the handshake sends its token in the clear: it is
// told unsupported_protocol and not to come back, before any auth.
func TestServer_BearerDaemonRefused(t *testing.T) {
	h := newHarness(t, admitAll(), nil)
	c := &testConn{Conn: h.dialRaw(t, http.Header{"Authorization": {"Bearer rwrun_old"}})}
	if gb := readGoodbye(t, c); gb.Code != daemon.GoodbyeCodeUnsupportedProtocol || gb.Retry || !strings.Contains(gb.Message, MinDaemonVersion) {
		t.Fatalf("goodbye = %+v", gb)
	}
	if n := len(h.api.authAsked); n != 0 {
		t.Fatalf("a bearer daemon reached auth %d times", n)
	}
}

// A daemon without the token's key can't prove it holds the token: refused,
// and the token never crossed the wire either way.
func TestServer_WrongTokenRefused(t *testing.T) {
	h := newHarness(t, admitAll(), nil)
	right := h.token
	h.mint(t)
	h.api.mu.Lock()
	h.api.keys[runnertoken.Hash(h.token)] = runnerpsk.TokenKey(right) // stored key of another token
	h.api.mu.Unlock()
	if gb := readGoodbye(t, h.dial(t)); gb.Code != daemon.GoodbyeCodeUnauthorized {
		t.Fatalf("goodbye = %+v", gb)
	}
}

// After the handshake every frame must decrypt: an unencrypted or tampered
// one closes the connection.
func TestServer_UnencryptedFrameAfterHandshakeCloses(t *testing.T) {
	h := newHarness(t, admitAll(), nil)
	for _, frame := range []func(c *testConn) error{
		func(c *testConn) error {
			return c.Write(t.Context(), websocket.MessageText, mustJSON(t, daemon.Envelope{Type: daemon.TypePing}))
		},
		func(c *testConn) error {
			sealed := c.send.Seal(mustJSON(t, daemon.Envelope{Type: daemon.TypePing}))
			sealed[0] ^= 1
			return c.Write(t.Context(), websocket.MessageBinary, sealed)
		},
	} {
		c, _ := h.connect(t, testHello("inst-1"))
		if err := frame(c); err != nil {
			t.Fatal(err)
		}
		for {
			env, err := tryReadEnv(c, 3*time.Second)
			if err != nil {
				break // closed
			}
			if env.Type == daemon.TypePong {
				t.Fatal("a frame that didn't decrypt was answered")
			}
		}
	}
}

// A second connection from the same install replaces the first: the older
// one is told goodbye, not to come back (two hosts sharing an install id
// would otherwise push each other off forever), and closed, and only the
// newer stays routable.
func TestServer_DuplicateInstall(t *testing.T) {
	h := newHarness(t, admitAll(), nil)
	first, _ := h.connect(t, testHello("inst-1"))
	other, _ := h.connect(t, testHello("inst-2"))
	_, w := h.connect(t, testHello("inst-1"))

	gb := readGoodbye(t, first)
	if gb.Code != daemon.GoodbyeCodeDuplicateInstall || gb.Retry || !strings.Contains(gb.Message, "another host") {
		t.Fatalf("goodbye = %+v", gb)
	}
	waitFor(t, time.Second, func() bool { return len(h.srv.RunnerConns("org-1", "rnr-1")) == 2 })
	if id, ok := h.srv.FingerprintConn("org-1", "rnr-1", "inst-1"); !ok || id != w.ConnectionID {
		t.Fatalf("FingerprintConn = %q %v, want the newer %q", id, ok, w.ConnectionID)
	}
	waitFor(t, time.Second, func() bool {
		var ok bool
		h.reg.read(func() { ok = len(h.reg.reasons) == 1 && h.reg.reasons[0] == "duplicate-install" })
		return ok
	})
	// The other install is untouched.
	writeEnv(t, other, daemon.Envelope{Type: daemon.TypePing})
	if env := readEnv(t, other); env.Type != daemon.TypePong {
		t.Fatalf("other install got %s", env.Type)
	}
}

func TestServer_ShutdownDrains(t *testing.T) {
	h := newHarness(t, admitAll(), nil)
	c, _ := h.connect(t, testHello("inst-1"))

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	h.srv.Shutdown(ctx)

	if gb := readGoodbye(t, c); gb.Code != daemon.GoodbyeCodeDraining || !gb.Retry || !gb.RetrySpread || gb.RetryAfterMs != drainRetryAfter {
		t.Fatalf("goodbye = %+v", gb)
	}
	// Shutdown waited for the deferred Unregister.
	h.reg.read(func() {
		if len(h.reg.reasons) != 1 || h.reg.reasons[0] != "server-shutdown" {
			t.Fatalf("unregister reasons = %v", h.reg.reasons)
		}
	})
	resp, err := http.Get(h.ts.URL + "/")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", resp.StatusCode)
	}
}

// CloseRunner with a token hash closes only the sockets that token opened,
// and tells them not to come back.
func TestServer_CloseRunnerFiltersByTokenHash(t *testing.T) {
	h := newHarness(t, admitAll(), nil)
	revoked, _ := h.connect(t, testHello("inst-1"))
	revokedHash := h.srv.lookup(h.onlyConn(t)).tokenHash
	h.mint(t)
	kept, _ := h.connect(t, testHello("inst-2"))

	h.srv.CloseRunner("org-1", "rnr-1", revokedHash, msg.DisconnectReasonTokenRevoked)
	if gb := readGoodbye(t, revoked); gb.Code != daemon.GoodbyeCodeRevoked || gb.Retry {
		t.Fatalf("goodbye = %+v", gb)
	}
	waitFor(t, time.Second, func() bool { return len(h.srv.RunnerConns("org-1", "rnr-1")) == 1 })

	h.srv.CloseRunner("org-1", "rnr-1", "", msg.DisconnectReasonRunnerDeleted)
	if gb := readGoodbye(t, kept); gb.Code != daemon.GoodbyeCodeRevoked {
		t.Fatalf("goodbye = %+v", gb)
	}
	waitFor(t, time.Second, func() bool { return len(h.srv.RunnerConns("org-1", "rnr-1")) == 0 })
	h.reg.read(func() {
		if h.reg.reasons[0] != msg.DisconnectReasonTokenRevoked {
			t.Fatalf("reasons = %v", h.reg.reasons)
		}
	})
}

// A hello past maxHelloBytes is cut off by the read limit, even when session
// frames may be larger.
func TestServer_HelloOverReadLimitRefused(t *testing.T) {
	h := newHarness(t, admitAll(), func(c *Config) {
		c.Session = Session{HeartbeatInterval: 10 * time.Second, HeartbeatTimeout: 30 * time.Second, StatsInterval: time.Minute, MaxFrameBytes: 4 << 20}
	})
	hello := testHello("inst-1")
	hello.Executions = make([]daemon.InventoryEntry, maxHelloBytes/16)
	data, _ := json.Marshal(hello)
	c := h.dial(t)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	_ = c.writeSealed(ctx, mustEnvelope(t, data))
	if _, err := tryReadEnv(c, 3*time.Second); err == nil {
		t.Fatal("an oversized hello got an answer")
	}
	if n := len(h.reg.live()); n != 0 {
		t.Fatalf("oversized hello registered %d times", n)
	}
}

// A rejected token is refused before any of the hello is read: reading
// buffers the whole decompressed message, so a stranger's never-finished
// deflated hello would otherwise pin ~1 MiB of station memory per socket
// for the hello timeout, at ~1 KB of the attacker's bandwidth.
func TestServer_RejectedTokenRefusedBeforeHello(t *testing.T) {
	h := newHarness(t, &fakeAPI{auth: func(msg.RunnerAuthRequest) (msg.RunnerAuthReply, error) {
		return msg.RunnerAuthReply{Reason: "unknown_token"}, nil
	}}, func(c *Config) { c.HelloTimeout = 10 * time.Second })
	c := h.dial(t)
	// No hello is sent: the goodbye must come anyway, long before the
	// hello timeout.
	env, err := tryReadEnv(c, 2*time.Second)
	if err != nil || env.Type != daemon.TypeGoodbye {
		t.Fatalf("no goodbye before the hello: env=%+v err=%v", env, err)
	}
	var gb daemon.Goodbye
	if err := json.Unmarshal(env.Data, &gb); err != nil || gb.Code != daemon.GoodbyeCodeUnauthorized {
		t.Fatalf("goodbye = %+v (%v)", gb, err)
	}
}

func mustEnvelope(t *testing.T, hello json.RawMessage) []byte {
	t.Helper()
	b, err := json.Marshal(daemon.Envelope{Type: daemon.TypeHello, Data: hello})
	if err != nil {
		t.Fatal(err)
	}
	return b
}
