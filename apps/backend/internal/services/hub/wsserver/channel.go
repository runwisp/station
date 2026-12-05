package wsserver

import (
	"context"
	"crypto/mlkem"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"

	"github.com/coder/websocket"

	"github.com/runwisp/station-backend/internal/auth/runnerpsk"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/protocol/daemon"
)

// The daemon authenticates with the protocol's handshake (the AsyncAPI
// spec's Authentication): it proves it holds the runner token's key without
// sending the token, and every frame after that is encrypted with keys only
// the two ends know. Nothing rests on a TLS certificate, so a forged one can
// neither read the session nor speak for either end.

// maxAuthFrameBytes caps each authentication frame. A stranger's socket
// costs no more than that until the API has checked its proof.
const maxAuthFrameBytes = 4 << 10

// channel is an authenticated connection's encryption.
type channel struct {
	ws *websocket.Conn
	// mu keeps the send counter and the socket's frame order the same: a
	// nonce used twice, or frames sent out of counter order, would break the
	// channel. Every write after the handshake goes through write.
	mu   sync.Mutex
	send *runnerpsk.Counter
	// recv is used by one reader at a time: readHello, then readLoop.
	recv *runnerpsk.Counter
}

func newChannel(ws *websocket.Conn, reply msg.RunnerAuthReply) (*channel, error) {
	send, err := runnerpsk.NewCounter(reply.KeyS2D)
	if err != nil {
		return nil, err
	}
	recv, err := runnerpsk.NewCounter(reply.KeyD2S)
	if err != nil {
		return nil, err
	}
	return &channel{ws: ws, send: send, recv: recv}, nil
}

// write encrypts frame and sends it.
func (c *channel) write(ctx context.Context, frame []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ws.Write(ctx, websocket.MessageBinary, c.send.Seal(frame))
}

// errUnencrypted is a text frame after the handshake: never from a daemon
// that holds the keys.
var errUnencrypted = errors.New("unencrypted frame after the handshake")

// open decrypts one frame read off the socket, in place.
func (c *channel) open(typ websocket.MessageType, data []byte) ([]byte, error) {
	if typ != websocket.MessageBinary {
		return nil, errUnencrypted
	}
	plain, err := c.recv.Open(data)
	if err != nil {
		return nil, errors.New("a frame failed to decrypt")
	}
	return plain, nil
}

// authResult is a finished handshake.
type authResult struct {
	ch        *channel
	reply     msg.RunnerAuthReply
	tokenHash string
}

// authenticate plays the station's side of the handshake. ok=false means the
// socket was refused (goodbye sent and closed). Its goodbyes go out
// unencrypted, so a daemon only ever retries them.
func (s *Server) authenticate(ctx context.Context, c *websocket.Conn, r *http.Request) (authResult, bool) {
	c.SetReadLimit(maxAuthFrameBytes)
	actx, cancel := context.WithTimeout(ctx, s.helloTimeout)
	defer cancel()

	init, f1, err := readAuthFrame[daemon.AuthInit](actx, c, daemon.TypeAuthInit)
	if err != nil {
		s.refuse(ctx, c, nil, protocolError(err))
		return authResult{}, false
	}
	ekBytes, err := base64.StdEncoding.DecodeString(init.Ek)
	ek, ekErr := mlkem.NewEncapsulationKey768(ekBytes)
	if init.Org == "" || len(init.Org) > maxInstallIDLen || !isTokenHash(init.Token) || err != nil || ekErr != nil {
		s.refuse(ctx, c, nil, protocolError(errors.New("malformed auth:init")))
		return authResult{}, false
	}
	shared, ct := ek.Encapsulate()
	nonce := make([]byte, 32)
	_, _ = rand.Read(nonce)
	f2, err := encodeFrame(daemon.Envelope{Type: daemon.TypeAuthChallenge}, daemon.AuthChallenge{
		Nonce: base64.StdEncoding.EncodeToString(nonce),
		Ct:    base64.StdEncoding.EncodeToString(ct),
	})
	if err != nil || writeFrame(actx, c, f2) != nil {
		_ = c.CloseNow()
		return authResult{}, false
	}
	proof, _, err := readAuthFrame[daemon.AuthProof](actx, c, daemon.TypeAuthProof)
	mac, macErr := base64.StdEncoding.DecodeString(proof.Mac)
	if err != nil || macErr != nil {
		s.refuse(ctx, c, nil, protocolError(errors.Join(err, macErr)))
		return authResult{}, false
	}

	reply, err := s.askAuth(actx, msg.RunnerAuthRequest{
		OrgID:      init.Org,
		TokenHash:  init.Token,
		Shared:     shared,
		Transcript: runnerpsk.TranscriptHash(f1, f2),
		Proof:      mac,
		IP:         s.clientIP(r),
	})
	if gb, refused := authGoodbye(reply, err); refused {
		if err != nil {
			s.logger.Warn("ws auth: request error", "err", err)
		}
		s.refuse(ctx, c, nil, gb)
		return authResult{}, false
	}
	ch, err := newChannel(c, reply)
	if err != nil {
		s.refuse(ctx, c, nil, overloaded("the station couldn't key the connection"))
		return authResult{}, false
	}
	return authResult{ch: ch, reply: reply, tokenHash: init.Token}, true
}

// readAuthFrame reads one authentication frame of type typ, returning its
// payload and its exact bytes (which the transcript covers).
func readAuthFrame[T any](ctx context.Context, c *websocket.Conn, typ string) (T, []byte, error) {
	var out T
	mt, raw, err := c.Read(ctx)
	if err != nil {
		return out, nil, fmt.Errorf("read %s: %w", typ, err)
	}
	var env daemon.Envelope
	if mt != websocket.MessageText || json.Unmarshal(raw, &env) != nil || env.Type != typ {
		return out, nil, fmt.Errorf("expected %s", typ)
	}
	if err := json.Unmarshal(env.Data, &out); err != nil {
		return out, nil, fmt.Errorf("decode %s: %w", typ, err)
	}
	return out, raw, nil
}

func isTokenHash(s string) bool {
	b, err := hex.DecodeString(s)
	return err == nil && len(b) == 32
}

func protocolError(err error) daemon.Goodbye {
	return daemon.Goodbye{Code: daemon.GoodbyeCodeProtocolError, Message: err.Error(), Retry: true, RetryAfterMs: overloadedRetryAfter}
}

// bearerGoodbye refuses a daemon that predates the handshake: it sends its
// token in the upgrade's Authorization header (the one place this server
// still looks at it). retry is false: the same binary is refused again, and
// an upgrade restarts the daemon.
func bearerGoodbye() daemon.Goodbye {
	return daemon.Goodbye{
		Code:    daemon.GoodbyeCodeUnsupportedProtocol,
		Message: "this daemon sends its runner token in the clear, which Station no longer accepts: upgrade RunWisp to " + MinDaemonVersion + " or newer and mint a new runner token",
	}
}
