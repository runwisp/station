package wsserver

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/coder/websocket"
)

// The read budget bounds the bytes every connection's in-flight incoming
// frames hold together. Each frame (the hello included) is buffered whole
// before it is handled, up to the read limit, and permessage-deflate lets a
// peer pin that much memory with a few KB of bandwidth by never finishing the
// message. The per-connection read limit alone leaves the total to the number
// of sockets, which runner tokens (free to mint on signup) make
// unbounded; the budget makes it a constant.
const (
	// DefaultReadBudget is the station-wide budget, in bytes. Far above a
	// busy fleet's needs: logs reach the station as blob uploads, so frames
	// are mostly small updates and pings.
	DefaultReadBudget = 256 << 20
	// DefaultReadBudgetWait is how long a frame waits for budget before its
	// connection is closed with a retryable goodbye, which frees what it
	// holds. The bounded wait is what keeps connections that each hold part
	// of the budget and wait for more from stalling for good.
	DefaultReadBudgetWait = 10 * time.Second
)

// readChunk is the most of a frame read, and charged to the budget, at once.
const readChunk = 32 << 10

// errReadBudget is readFrame's error when the budget stayed exhausted for
// the whole wait.
var errReadBudget = errors.New("the station is short of memory for incoming frames")

// readFrame reads one message like websocket.Conn.Read, charging every byte
// to the read budget before it is read. It also returns what the frame holds
// of the budget; the caller releases it once done with data. On error nothing is
// held. The budget counts frame bytes: the slice holding them may be a
// little larger (append's growth, as in io.ReadAll).
func (s *Server) readFrame(ctx context.Context, c *websocket.Conn) (websocket.MessageType, []byte, int64, error) {
	typ, r, err := c.Reader(ctx)
	if err != nil {
		return 0, nil, 0, err
	}
	data := make([]byte, 0, 512)
	var held int64
	for {
		if len(data) == cap(data) {
			data = append(data, 0)[:len(data)]
		}
		window := min(cap(data)-len(data), readChunk)
		if err := s.chargeRead(ctx, int64(window)); err != nil {
			s.readBudget.Release(held)
			return 0, nil, 0, err
		}
		n, err := r.Read(data[len(data) : len(data)+window])
		data = data[:len(data)+n]
		held += int64(n)
		s.readBudget.Release(int64(window - n))
		if errors.Is(err, io.EOF) {
			return typ, data, held, nil
		}
		if err != nil {
			s.readBudget.Release(held)
			return 0, nil, 0, err
		}
	}
}

// chargeRead takes n bytes of the read budget, waiting at most
// s.readBudgetWait for them.
func (s *Server) chargeRead(ctx context.Context, n int64) error {
	if s.readBudget.TryAcquire(n) {
		return nil
	}
	wctx, cancel := context.WithTimeout(ctx, s.readBudgetWait)
	defer cancel()
	if err := s.readBudget.Acquire(wctx, n); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errReadBudget
	}
	return nil
}
