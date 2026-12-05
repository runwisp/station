package wsserver

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"strings"

	"github.com/runwisp/station-backend/internal/platform/ptr"

	"github.com/coder/websocket"

	"github.com/runwisp/station-backend/internal/protocol/daemon"
)

// encodeFrame builds one protocol frame: env's header fields with data as
// its payload (absent when nil). The payload is spliced in after the header
// rather than marshalled as the envelope's json.RawMessage, which json
// re-scans and copies at more than the cost of encoding it.
func encodeFrame(env daemon.Envelope, data any) ([]byte, error) {
	env.Data = nil
	head, err := json.Marshal(env)
	if err != nil || data == nil {
		return head, err
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	frame := make([]byte, 0, len(head)+len(`,"data":`)+len(raw))
	frame = append(frame, head[:len(head)-1]...) // without its closing brace
	frame = append(frame, `,"data":`...)
	frame = append(frame, raw...)
	return append(frame, '}'), nil
}

// writeFrame writes one unencrypted frame straight to the socket, bounded by
// the write timeout. Only for the handshake's frames and the goodbyes before
// it keyed the channel.
func writeFrame(ctx context.Context, c *websocket.Conn, frame []byte) error {
	writeCtx, cancel := context.WithTimeout(ctx, DefaultWriteTimeout)
	defer cancel()
	return c.Write(writeCtx, websocket.MessageText, frame)
}

// writeSealed is writeFrame through the channel: everything after the
// handshake, before the write loop takes over.
func writeSealed(ctx context.Context, ch *channel, frame []byte) error {
	writeCtx, cancel := context.WithTimeout(ctx, DefaultWriteTimeout)
	defer cancel()
	return ch.write(writeCtx, frame)
}

// peerIP is the TCP peer's address; forwarding headers are not believed.
func peerIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// nilIfBlank is the trimmed s, or nil when nothing is left.
func nilIfBlank(s string) *string {
	return ptr.NilIfZero(strings.TrimSpace(s))
}
