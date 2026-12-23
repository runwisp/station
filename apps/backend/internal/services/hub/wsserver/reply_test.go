package wsserver

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/protocol/daemon"
)

// A result that finds the send buffer full closes the connection with a
// goodbye: the daemon reconnects and asks again rather than waiting forever.
func TestReplyClosesConnectionWhenBufferFull(t *testing.T) {
	accepted := make(chan *websocket.Conn, 1)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		accepted <- c
		<-r.Context().Done()
	}))
	defer ts.Close()
	client, _, err := websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(ts.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.CloseNow()

	s := New(Config{Logger: slog.New(slog.DiscardHandler)})
	ws := <-accepted
	ch, peer := pairedChannel(t, ws, client)
	conn := &WSConn{ID: "c-1", OrgID: "o", RunnerID: "r", ws: ws, ch: ch, send: make(chan []byte)} // never any room
	s.add(conn)
	if err := s.Reply("c-1", "cmd-1", nil, nil); !errors.Is(err, ErrSendBufferFull) {
		t.Fatalf("Reply = %v, want ErrSendBufferFull", err)
	}
	if gb := readGoodbye(t, peer); gb.Code != daemon.GoodbyeCodeOverloaded || !gb.Retry {
		t.Fatalf("goodbye = %+v", gb)
	}
	if conn.reason() != "reply-dropped" {
		t.Fatalf("reason = %q", conn.reason())
	}
}

// A stream command (no timeout) gets one once the station cancels it, so a
// daemon that never answers the cancel doesn't leave it pending.
func TestCancelBoundsAStreamCommand(t *testing.T) {
	clk := timex.NewFake()
	s := New(Config{Logger: slog.New(slog.DiscardHandler), Clock: clk, CommandTimeout: time.Minute})
	conn := &WSConn{ID: "c-1", OrgID: "o", RunnerID: "r", send: make(chan []byte, 4), pending: map[string]*pending{}}
	s.add(conn)
	var got error
	id, err := s.Command("c-1", Command{Type: daemon.TypeLogSearch, Timeout: -1, OnResult: func(_ json.RawMessage, err error) { got = err }})
	if err != nil {
		t.Fatal(err)
	}
	conn.expirePending(clk.Now().Add(time.Hour))
	if got != nil || conn.peekPending(id) == nil {
		t.Fatal("a stream expired before it was cancelled")
	}
	if err := s.Send("c-1", daemon.TypeCancel, daemon.Cancel{Command: id}); err != nil {
		t.Fatal(err)
	}
	conn.expirePending(clk.Now().Add(time.Minute + time.Second))
	if !errors.Is(got, ErrCommandTimeout) || conn.peekPending(id) != nil {
		t.Fatalf("cancelled stream: result %v, still pending %v", got, conn.peekPending(id) != nil)
	}
}

// Commands that fill the buffer, as a reconnect's reapply does, leave room
// for a result.
func TestCommandsLeaveRoomForReplies(t *testing.T) {
	s := New(Config{Logger: slog.New(slog.DiscardHandler)})
	conn := &WSConn{ID: "c-1", OrgID: "o", RunnerID: "r", send: make(chan []byte, DefaultSendBufferSize), pending: map[string]*pending{}}
	s.add(conn)
	sent := 0
	for range DefaultSendBufferSize + 6 {
		if _, err := s.Command("c-1", Command{Type: daemon.TypeServiceApply, Data: daemon.ServiceApply{TaskName: "web"}}); err == nil {
			sent++
		} else if !errors.Is(err, ErrSendBufferFull) {
			t.Fatal(err)
		}
	}
	if sent == 0 || sent >= DefaultSendBufferSize {
		t.Fatalf("%d applies sent", sent)
	}
	if err := s.Reply("c-1", "cmd-1", nil, nil); err != nil {
		t.Fatalf("Reply = %v", err)
	}
}
