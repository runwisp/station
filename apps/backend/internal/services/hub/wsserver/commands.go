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
// understand Feature, or says it is unavailable (Reason). Code is how the
// daemon would refuse it: forbidden when its local policy turned the feature
// off (`disabled`), else unsupported.
type FeatureError struct {
	Feature string
	Reason  string
	Code    daemon.ErrorCode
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
			return "", &FeatureError{Feature: f, Reason: reason, Code: conn.featureRefusal(f)}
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
	// The last quarter of the buffer is the results': a reconnect's reapply
	// keeps it full, and a result with no room closes the connection.
	if len(conn.send) < cap(conn.send)-cap(conn.send)/4 {
		select {
		case conn.send <- frame:
			return id, nil
		default:
		}
	}
	conn.takePending(id)
	return "", ErrSendBufferFull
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

// armCancel gives a cancelled command with no timeout (a stream) one: its
// result should follow the cancel, and a daemon that never sends it must not
// leave the command waiting for the connection's life.
func (s *Server) armCancel(connectionID, id string) {
	conn := s.lookup(connectionID)
	if conn == nil {
		return
	}
	conn.mu.Lock()
	defer conn.mu.Unlock()
	if p := conn.pending[id]; p != nil && p.deadline.IsZero() {
		p.deadline = s.clock.Now().Add(s.commandTimeout)
	}
}

// expirePending fails the commands whose deadline passed.
func (w *WSConn) expirePending(now time.Time) {
	w.mu.Lock()
	var expired []*pending
	for id, p := range w.pending {
		if !p.deadline.IsZero() && now.After(p.deadline) {
			expired = append(expired, p)
			delete(w.pending, id)
		}
	}
	w.mu.Unlock()
	for _, p := range expired {
		p.finish(nil, ErrCommandTimeout)
	}
}

// failPending fails every waiting command and refuses new ones: the
// connection is gone.
func (w *WSConn) failPending() {
	w.mu.Lock()
	all := w.pending
	w.pending = nil
	w.mu.Unlock()
	for _, p := range all {
		p.finish(nil, ErrConnectionClosed)
	}
}

func (p *pending) finish(data json.RawMessage, err error) {
	if p.onResult != nil {
		p.onResult(data, err)
	}
}

// resolve hands a result frame to the command it answers. A result for an
// unknown command (timed out already, or never sent) is dropped.
func (s *Server) resolve(conn *WSConn, env daemon.Envelope) {
	p := conn.takePending(env.ReplyTo)
	if p == nil {
		s.logger.Debug("wsserver: result for an unknown command", "connId", conn.ID, "replyTo", env.ReplyTo)
		return
	}
	if env.Error != nil {
		if s.metrics != nil {
			s.metrics.HubDaemonErrors.WithLabelValues(metrics.NormalizeDaemonErrorCode(string(env.Error.Code))).Inc()
		}
		p.finish(nil, env.Error)
		return
	}
	p.finish(env.Data, nil)
}

// stream hands a frame carrying replyTo (log:lines) to its command.
func (s *Server) stream(conn *WSConn, env daemon.Envelope) {
	p := conn.peekPending(env.ReplyTo)
	if p == nil || p.onFrame == nil {
		s.logger.Debug("wsserver: stream frame for an unknown command", "connId", conn.ID, "type", env.Type, "replyTo", env.ReplyTo)
		return
	}
	p.onFrame(env.Type, env.Data)
}

// unsupported answers a daemon command the station can't act on.
func (s *Server) unsupported(conn *WSConn, env daemon.Envelope, why string) {
	_ = s.Reply(conn.ID, env.ID, nil, Refusal(daemon.ErrorCodeUnsupported, why, false))
}

// Refusal is the error of a result refusing a command.
func Refusal(code daemon.ErrorCode, message string, retryable bool) *daemon.ErrorInfo {
	return &daemon.ErrorInfo{Code: code, Message: message, Retryable: retryable}
}
