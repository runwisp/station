package wsserver

import (
	"crypto/rand"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/runwisp/station-backend/internal/protocol/daemon"
)

// readBudgetSize is the harness servers' budget (default MaxFrameBytes).
const readBudgetSize = DefaultReadBudget

// A frame still arriving holds its bytes of the station-wide read budget, and
// gives them back once handled. Without the budget, sockets times the read
// limit is all the memory a runner token's holder can pin with deflated,
// never-finished frames.
func TestServer_InFlightFrameChargesReadBudget(t *testing.T) {
	h := newHarness(t, admitAll(), nil)
	c, _ := h.connect(t, testHello("inst-1"))

	w, err := c.Writer(t.Context(), websocket.MessageText)
	if err != nil {
		t.Fatal(err)
	}
	part := make([]byte, 256<<10)
	_, _ = rand.Read(part) // incompressible, so it all goes out now
	if _, err := w.Write(part); err != nil {
		t.Fatal(err)
	}
	// Most of the 256 KiB must be charged while the frame is unfinished.
	waitFor(t, 2*time.Second, func() bool {
		if h.srv.readBudget.TryAcquire(readBudgetSize - 200<<10) {
			h.srv.readBudget.Release(readBudgetSize - 200<<10)
			return false
		}
		return true
	})
	_ = w.Close()
	waitFor(t, 2*time.Second, func() bool {
		if h.srv.readBudget.TryAcquire(readBudgetSize) {
			h.srv.readBudget.Release(readBudgetSize)
			return true
		}
		return false
	})
}

// With the budget exhausted (other connections' frames hold it), a frame
// waits at most ReadBudgetWait, then its connection is closed with a
// retryable overloaded goodbye; a new socket's hello is refused the same way.
// Once the budget frees up, daemons get in again.
func TestServer_ReadBudgetExhausted(t *testing.T) {
	h := newHarness(t, admitAll(), func(c *Config) { c.ReadBudgetWait = 100 * time.Millisecond })
	c, _ := h.connect(t, testHello("inst-1"))

	if err := h.srv.readBudget.Acquire(t.Context(), readBudgetSize); err != nil {
		t.Fatal(err)
	}
	writeEnv(t, c, daemon.Envelope{Type: daemon.TypePing})
	if gb := readGoodbye(t, c); gb.Code != daemon.GoodbyeCodeOverloaded || !gb.Retry {
		t.Fatalf("goodbye = %+v, want a retryable overloaded", gb)
	}
	waitFor(t, time.Second, func() bool {
		var ok bool
		h.reg.read(func() { ok = len(h.reg.reasons) == 1 && h.reg.reasons[0] == "read-budget" })
		return ok
	})

	c2 := h.dial(t)
	writeEnv(t, c2, daemon.Envelope{Type: daemon.TypeHello, Data: mustJSON(t, testHello("inst-2"))})
	if gb := readGoodbye(t, c2); gb.Code != daemon.GoodbyeCodeOverloaded || !gb.Retry {
		t.Fatalf("hello goodbye = %+v, want a retryable overloaded", gb)
	}

	h.srv.readBudget.Release(readBudgetSize)
	h.connect(t, testHello("inst-3"))
}
