package wsserver

import (
	"context"
	"crypto/hmac"
	"crypto/mlkem"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/runwisp/station-backend/internal/auth/runnerpsk"
	"github.com/runwisp/station-backend/internal/auth/runnertoken"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/platform/wire"
	"github.com/runwisp/station-backend/internal/protocol/daemon"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// recordingRegistry is a real registry that records the events it publishes,
// so tests see the disconnect reasons and service statuses the hub reported.
type recordingRegistry struct {
	*memstate.ConnectionRegistry
	mu        sync.Mutex
	reasons   []string // disconnect reasons, in order
	svcStatus []msg.ServiceStatusEvent
}

func newRecordingRegistry() *recordingRegistry {
	r := &recordingRegistry{}
	r.ConnectionRegistry = memstate.NewConnectionRegistry(memstate.ConnRegistryDeps{Publisher: r, Logger: discardLogger()})
	return r
}

func (r *recordingRegistry) Publish(_ context.Context, _ string, payload any) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch p := payload.(type) {
	case msg.RunnerDisconnectedEvent:
		r.reasons = append(r.reasons, p.Reason)
	case msg.ServiceStatusEvent:
		r.svcStatus = append(r.svcStatus, p)
	}
	return nil
}

func (r *recordingRegistry) read(fn func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	fn()
}

// live lists rnr-1's live connections in org-1.
func (r *recordingRegistry) live() []domain.RunnerConnection {
	conns, _ := r.ListForOrg(context.Background(), "org-1", "rnr-1")
	return conns
}

// fakeAPI answers the handshake's two API questions. An authorized reply
// without session keys gets them derived from keys, as runnerauth does, and
// is refused when the daemon's proof doesn't match.
type fakeAPI struct {
	auth      func(msg.RunnerAuthRequest) (msg.RunnerAuthReply, error)
	keys      map[string][]byte // token key by token hash
	knownHash string
	mu        sync.Mutex
	authAsked []msg.RunnerAuthRequest
	hashAsked int
}

func (f *fakeAPI) Request(_ context.Context, topic string, data []byte, _ time.Duration) ([]byte, error) {
	switch topic {
	case msg.TopicReqRunnerAuth:
		var req msg.RunnerAuthRequest
		if err := wire.Decode(data, &req); err != nil {
			return nil, err
		}
		f.mu.Lock()
		f.authAsked = append(f.authAsked, req)
		f.mu.Unlock()
		reply, err := f.auth(req)
		if err != nil {
			return nil, err
		}
		if reply.Authorized && reply.KeyD2S == nil {
			f.mu.Lock()
			key := f.keys[req.TokenHash]
			f.mu.Unlock()
			keys, err := runnerpsk.SessionKeys(key, req.Shared, req.Transcript)
			if err != nil || key == nil || !hmac.Equal(req.Proof, runnerpsk.Proof(keys.MAC, req.Transcript)) {
				reply = msg.RunnerAuthReply{Reason: "invalid_token"}
			} else {
				reply.KeyD2S, reply.KeyS2D = keys.D2S, keys.S2D
			}
		}
		return wire.Encode(reply)
	case msg.TopicReqRunnerTasksHash:
		var req msg.RunnerTasksHashRequest
		if err := wire.Decode(data, &req); err != nil {
			return nil, err
		}
		f.mu.Lock()
		f.hashAsked++
		f.mu.Unlock()
		return wire.Encode(msg.RunnerTasksHashReply{Known: f.knownHash != "" && req.Hash == f.knownHash})
	}
	return nil, errors.New("unexpected topic " + topic)
}

func admitAll() *fakeAPI {
	return &fakeAPI{auth: func(msg.RunnerAuthRequest) (msg.RunnerAuthReply, error) {
		return msg.RunnerAuthReply{Authorized: true, OrgID: "org-1", RunnerID: "rnr-1", ExpiresAt: time.Now().Add(time.Hour)}, nil
	}}
}

type harness struct {
	srv   *Server
	reg   *recordingRegistry
	api   *fakeAPI
	ts    *httptest.Server
	token string

	mu      sync.Mutex
	inbound []InboundFrame
	handle  func(InboundFrame) error
}

// newHarness starts a server; tweak adjusts its config.
func newHarness(t *testing.T, api *fakeAPI, tweak func(*Config)) *harness {
	t.Helper()
	h := &harness{reg: newRecordingRegistry(), api: api}
	h.mint(t)
	cfg := Config{
		AuthRequester:      api,
		Registry:           h.reg.ConnectionRegistry,
		Logger:             discardLogger(),
		Clock:              timex.System(),
		AuthRequestTimeout: 2 * time.Second,
		HelloTimeout:       time.Second,
	}
	if tweak != nil {
		tweak(&cfg)
	}
	h.srv = New(cfg)
	h.srv.SetInboundHandler(func(f InboundFrame) error {
		h.mu.Lock()
		h.inbound = append(h.inbound, f)
		handle := h.handle
		h.mu.Unlock()
		if handle != nil {
			return handle(f)
		}
		return ErrUnhandled
	})
	h.ts = httptest.NewServer(h.srv.Handler())
	t.Cleanup(h.ts.Close)
	return h
}

func (h *harness) setHandler(fn func(InboundFrame) error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.handle = fn
}

func (h *harness) frames(typ string) []InboundFrame {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []InboundFrame
	for _, f := range h.inbound {
		if f.Type == typ {
			out = append(out, f)
		}
	}
	return out
}

// mint gives the harness a fresh runner token, one the fake API knows.
func (h *harness) mint(t *testing.T) {
	t.Helper()
	token, hash, key, _, err := runnertoken.Mint("org-1", "rnr-1")
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	h.token = token
	h.api.mu.Lock()
	if h.api.keys == nil {
		h.api.keys = map[string][]byte{}
	}
	h.api.keys[hash] = key
	h.api.mu.Unlock()
}

func (h *harness) url() string { return "ws" + strings.TrimPrefix(h.ts.URL, "http") + "/" }

// dialRaw opens a socket with the v1 subprotocol and header, offering
// compression (which the station declines).
func (h *harness) dialRaw(t *testing.T, header http.Header) *websocket.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	c, resp, err := websocket.Dial(ctx, h.url(), &websocket.DialOptions{
		Subprotocols:    []string{daemon.Subprotocol},
		HTTPHeader:      header,
		CompressionMode: websocket.CompressionNoContextTakeover,
	})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	if ext := resp.Header.Get("Sec-WebSocket-Extensions"); ext != "" {
		t.Fatalf("extensions = %q, want none: encrypted frames don't compress", ext)
	}
	t.Cleanup(func() { _ = c.CloseNow() })
	return c
}

// testConn is a daemon's end of an authenticated socket: what it writes is
// encrypted, what it reads decrypted. An unencrypted frame (a refusal before
// the channel was keyed) is read as it is.
type testConn struct {
	*websocket.Conn
	mu         sync.Mutex
	send, recv *runnerpsk.Counter
}

// dial opens a socket and runs the daemon's side of the handshake with the
// harness token, returning once auth:proof is sent (the station's refusal,
// if any, is read after).
func (h *harness) dial(t *testing.T) *testConn {
	t.Helper()
	return authenticate(t, h.dialRaw(t, nil), h.token)
}

func authenticate(t *testing.T, c *websocket.Conn, token string) *testConn {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	org := strings.Split(strings.TrimPrefix(token, "rwrun_"), ".")[0]
	dk, err := mlkem.GenerateKey768()
	if err != nil {
		t.Fatal(err)
	}
	nonce := make([]byte, 32)
	_, _ = rand.Read(nonce)
	f1 := mustJSON(t, daemon.Envelope{Type: daemon.TypeAuthInit, Data: mustJSON(t, daemon.AuthInit{
		Org: org, Token: runnerpsk.TokenHash(token),
		Nonce: base64.StdEncoding.EncodeToString(nonce),
		Ek:    base64.StdEncoding.EncodeToString(dk.EncapsulationKey().Bytes()),
	})})
	if err := c.Write(ctx, websocket.MessageText, f1); err != nil {
		t.Fatalf("write auth:init: %v", err)
	}
	_, f2, err := c.Read(ctx)
	if err != nil {
		t.Fatalf("read auth:challenge: %v", err)
	}
	var env daemon.Envelope
	var challenge daemon.AuthChallenge
	if json.Unmarshal(f2, &env) != nil || env.Type != daemon.TypeAuthChallenge || json.Unmarshal(env.Data, &challenge) != nil {
		t.Fatalf("expected auth:challenge, got %s", f2)
	}
	ct, _ := base64.StdEncoding.DecodeString(challenge.Ct)
	shared, err := dk.Decapsulate(ct)
	if err != nil {
		t.Fatal(err)
	}
	th := runnerpsk.TranscriptHash(f1, f2)
	keys, err := runnerpsk.SessionKeys(runnerpsk.TokenKey(token), shared, th)
	if err != nil {
		t.Fatal(err)
	}
	f3 := mustJSON(t, daemon.Envelope{Type: daemon.TypeAuthProof, Data: mustJSON(t, daemon.AuthProof{
		Mac: base64.StdEncoding.EncodeToString(runnerpsk.Proof(keys.MAC, th)),
	})})
	if err := c.Write(ctx, websocket.MessageText, f3); err != nil {
		t.Fatalf("write auth:proof: %v", err)
	}
	send, _ := runnerpsk.NewCounter(keys.D2S)
	recv, _ := runnerpsk.NewCounter(keys.S2D)
	return &testConn{Conn: c, send: send, recv: recv}
}

// pairedChannel keys a server socket and its client with fixed keys, for
// tests that build a connection without the handshake.
func pairedChannel(t *testing.T, server, client *websocket.Conn) (*channel, *testConn) {
	t.Helper()
	d2s, s2d := make([]byte, 32), make([]byte, 32)
	s2d[0] = 1
	ch, err := newChannel(server, msg.RunnerAuthReply{KeyD2S: d2s, KeyS2D: s2d})
	if err != nil {
		t.Fatal(err)
	}
	send, _ := runnerpsk.NewCounter(d2s)
	recv, _ := runnerpsk.NewCounter(s2d)
	return ch, &testConn{Conn: client, send: send, recv: recv}
}

// writeSealed sends frame encrypted.
func (c *testConn) writeSealed(ctx context.Context, frame []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.Write(ctx, websocket.MessageBinary, c.send.Seal(frame))
}

func testHello(instance string) daemon.Hello {
	return daemon.Hello{
		InstallID:  instance,
		Agent:      &daemon.AgentInfo{Version: "1.13.0", Os: "linux", Arch: "amd64", Host: "box"},
		Features:   map[string]*daemon.FeatureStatus{"exec.shell": {State: daemon.FeatureStateAvailable}},
		Executions: []daemon.InventoryEntry{},
	}
}

// connect dials, sends hello and returns the socket with its welcome.
func (h *harness) connect(t *testing.T, hello daemon.Hello) (*testConn, daemon.Welcome) {
	t.Helper()
	c := h.dial(t)
	writeEnv(t, c, daemon.Envelope{Type: daemon.TypeHello, Data: mustJSON(t, hello)})
	env := readEnv(t, c)
	if env.Type != daemon.TypeWelcome {
		t.Fatalf("first frame = %s %s, want welcome", env.Type, env.Data)
	}
	var w daemon.Welcome
	if err := json.Unmarshal(env.Data, &w); err != nil {
		t.Fatalf("decode welcome: %v", err)
	}
	return c, w
}

func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return raw
}

func writeEnv(t *testing.T, c *testConn, env daemon.Envelope) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if err := c.writeSealed(ctx, mustJSON(t, env)); err != nil {
		t.Fatalf("write: %v", err)
	}
}

func readEnv(t *testing.T, c *testConn) daemon.Envelope {
	t.Helper()
	env, err := tryReadEnv(c, 3*time.Second)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	return env
}

func tryReadEnv(c *testConn, timeout time.Duration) (daemon.Envelope, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	typ, data, err := c.Read(ctx)
	if err != nil {
		return daemon.Envelope{}, err
	}
	if typ == websocket.MessageBinary {
		if data, err = c.recv.Open(data); err != nil {
			return daemon.Envelope{}, err
		}
	}
	var env daemon.Envelope
	err = json.Unmarshal(data, &env)
	return env, err
}

// readGoodbye reads frames until a goodbye (acks may come first).
func readGoodbye(t *testing.T, c *testConn) daemon.Goodbye {
	t.Helper()
	for {
		env := readEnv(t, c)
		if env.Type != daemon.TypeGoodbye {
			continue
		}
		var gb daemon.Goodbye
		if err := json.Unmarshal(env.Data, &gb); err != nil {
			t.Fatalf("decode goodbye: %v", err)
		}
		return gb
	}
}

func waitFor(t *testing.T, timeout time.Duration, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("condition not met within %s", timeout)
}

// onlyConn returns the id of the runner's single live connection.
func (h *harness) onlyConn(t *testing.T) string {
	t.Helper()
	var ids []string
	waitFor(t, time.Second, func() bool {
		ids = h.srv.RunnerConns("org-1", "rnr-1")
		return len(ids) == 1
	})
	return ids[0]
}
