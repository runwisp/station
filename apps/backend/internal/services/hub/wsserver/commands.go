package wsserver

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/runwisp/station-backend/internal/platform/metrics"
	"github.com/runwisp/station-backend/internal/protocol/daemon"
)

// This file is the command table: every station-to-daemon command carries an
// id, and the daemon answers it with exactly one result whose replyTo names
// it (a log subscription streams log:lines with the same replyTo first). A
// command waits here, per connection, until its result, its timeout or the
// connection's end.

// Command is one station-to-daemon command.
type Command struct {
	Type string
	// Requires lists the optional features the daemon must have; Command
	// refuses up front (FeatureError) when it lacks one, and the daemon
	// refuses too if it somehow does.
	Requires []string
	Data     any
	// Timeout bounds the wait for the result: 0 is the server default,
	// negative none (a stream that ends with its result).
	Timeout time.Duration
	// OnFrame gets each non-result frame whose replyTo names the command.
	OnFrame func(typ string, data json.RawMessage)
	// OnResult is called once, with the command's own result (empty for
	// none) or with why there is none: the daemon's refusal
	// (*daemon.ErrorInfo), ErrCommandTimeout or ErrConnectionClosed. It runs
	// on the connection's read loop: keep it short.
	OnResult func(data json.RawMessage, err error)
}

// Command errors that are not the daemon's.
var (
	ErrCommandTimeout   = errors.New("wsserver: no result before the timeout")
	ErrConnectionClosed = errors.New("wsserver: connection closed before the result")
)

// FeatureError refuses a command the daemon can't act on: it doesn't
// understand Feature, or says it is unavailable (Reason).
type FeatureError struct {
	Feature string
	Reason  string
}

func (e *FeatureError) Error() string {
	return fmt.Sprintf("daemon can't use %s: %s", e.Feature, e.Reason)
}

type pending struct {
	onFrame  func(string, json.RawMessage)
	onResult func(json.RawMessage, error)
	deadline time.Time // zero: none
}

// Command sends c to the connection and returns its id. c.OnResult (if set)
// is called exactly once, unless Command returns an error.
func (s *Server) Command(connectionID string, c Command) (string, error) {
	conn := s.lookup(connectionID)
	if conn == nil {
		return "", ErrUnknownConnection
	}
	for _, f := range c.Requires {
		if ok, reason := conn.feature(f); !ok {
			return "", &FeatureError{Feature: f, Reason: reason}
		}
	}
	id := ulid.Make().String()
	frame, err := encodeFrame(daemon.Envelope{Type: c.Type, ID: id, Requires: c.Requires}, c.Data)
	if err != nil {
		return "", err
	}
	p := &pending{onFrame: c.OnFrame, onResult: c.OnResult}
	switch timeout := c.Timeout; {
	case timeout == 0:
		p.deadline = s.clock.Now().Add(s.commandTimeout)
	case timeout > 0:
		p.deadline = s.clock.Now().Add(timeout)
	}
	conn.mu.Lock()
	if conn.pending == nil {
		conn.mu.Unlock()
		return "", ErrConnectionClosed
	}
	conn.pending[id] = p
	conn.mu.Unlock()
	select {
	case conn.send <- frame:
		return id, nil
	default:
		conn.takePending(id)
		return "", ErrSendBufferFull
	}
}

// takePending removes and returns the command id, nil when unknown.
func (w *WSConn) takePending(id string) *pending {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.pending[id]
	delete(w.pending, id)
	return p
}

func (w *WSConn) peekPending(id string) *pending {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.pending[id]
}

