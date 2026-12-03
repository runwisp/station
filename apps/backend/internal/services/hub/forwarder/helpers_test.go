package forwarder

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/protocol/daemon"
	"github.com/runwisp/station-backend/internal/services/hub/wsserver"
)

type recordedPublish struct {
	topic   string
	payload any
}

type recPublisher struct {
	mu    sync.Mutex
	calls []recordedPublish
	err   error
}

func (p *recPublisher) Publish(_ context.Context, topic string, payload any) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = append(p.calls, recordedPublish{topic: topic, payload: payload})
	return p.err
}

func (p *recPublisher) snapshot() []recordedPublish {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]recordedPublish(nil), p.calls...)
}

// sentCommand is one Command the forwarder sent.
type sentCommand struct {
	connID string
	id     string
	cmd    wsserver.Command
}

type reply struct {
	connID, replyTo string
	data            json.RawMessage
	failure         *daemon.ErrorInfo
}

// fakeSender stands in for the hub's connections. conns lists each
// runner's connections newest first; features gates Requires like the real
// server.
type fakeSender struct {
	mu       sync.Mutex
	conns    map[string][]string        // {orgID:runnerID} -> connIDs
	fps      map[string]string          // connID -> fingerprint
	features map[string]map[string]bool // connID -> feature -> available
	commands []sentCommand
	frames   []sentFrame
	replies  []reply
	// answer, when set, answers every Command synchronously.
	answer func(sentCommand) (json.RawMessage, error)
	// onCommand, when set, runs inside Command before it returns the id.
	onCommand func()
	nextID    int
	// full fails the next full Commands with ErrSendBufferFull.
	full int
}

func newSender(conns map[string][]string) *fakeSender {
	return &fakeSender{conns: conns, fps: map[string]string{}, features: map[string]map[string]bool{}}
}

func (s *fakeSender) setConns(key string, ids ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.conns[key] = ids
}

func (s *fakeSender) grant(connID string, features ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.features[connID] == nil {
		s.features[connID] = map[string]bool{}
	}
	for _, f := range features {
		s.features[connID][f] = true
	}
}

func (s *fakeSender) Command(connID string, c wsserver.Command) (string, error) {
	s.mu.Lock()
	if s.full > 0 {
		s.full--
		s.mu.Unlock()
		return "", wsserver.ErrSendBufferFull
	}
	for _, f := range c.Requires {
		if !s.features[connID][f] {
			s.mu.Unlock()
			return "", &wsserver.FeatureError{Feature: f, Reason: "not advertised", Code: daemon.ErrorCodeUnsupported}
		}
	}
	s.nextID++
	sc := sentCommand{connID: connID, id: "cmd-" + strconv.Itoa(s.nextID), cmd: c}
	s.commands = append(s.commands, sc)
	answer, onCommand := s.answer, s.onCommand
	s.mu.Unlock()
	if onCommand != nil {
		onCommand()
	}
	if answer != nil && c.OnResult != nil {
		c.OnResult(answer(sc))
	}
	return sc.id, nil
}

// sentFrame is one non-command frame the forwarder sent.
type sentFrame struct {
	connID, typ string
	data        any
}

func (s *fakeSender) Send(connID, typ string, data any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.frames = append(s.frames, sentFrame{connID, typ, data})
	return nil
}

// framesOf is the frames of type typ sent so far.
func (s *fakeSender) framesOf(typ string) []sentFrame {
	var out []sentFrame
	for _, f := range s.sentFrames() {
		if f.typ == typ {
			out = append(out, f)
		}
	}
	return out
}

func (s *fakeSender) sentFrames() []sentFrame {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]sentFrame(nil), s.frames...)
}

func (s *fakeSender) Reply(connID, replyTo string, data any, failure *daemon.ErrorInfo) error {
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.replies = append(s.replies, reply{connID, replyTo, raw, failure})
	return nil
}

func (s *fakeSender) RunnerConns(orgID, runnerID string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conns[orgID+":"+runnerID]
}

func (s *fakeSender) FingerprintConn(orgID, runnerID, fingerprint string) (string, bool) {
	for _, id := range s.RunnerConns(orgID, runnerID) {
		s.mu.Lock()
		fp := s.fps[id]
		s.mu.Unlock()
		if fp == fingerprint {
			return id, true
		}
	}
	return "", false
}

func (s *fakeSender) AbsoluteURL(_, u string) string {
	if len(u) > 0 && u[0] == '/' {
		return "https://station.test" + u
	}
	return u
}

// sent returns the commands of type typ (all when typ is empty).
func (s *fakeSender) sent(typ string) []sentCommand {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []sentCommand
	for _, c := range s.commands {
		if typ == "" || c.cmd.Type == typ {
			out = append(out, c)
		}
	}
	return out
}

func (s *fakeSender) waitReply(t *testing.T) reply {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		if len(s.replies) > 0 {
			r := s.replies[0]
			s.replies = s.replies[1:]
			s.mu.Unlock()
			return r
		}
		s.mu.Unlock()
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("no reply")
	return reply{}
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func newForwarder(sender wsserver.Sender, pub *recPublisher) *Forwarder {
	return New(Deps{QueuePublisher: &recPublisher{}, Sender: sender, Publisher: pub, Logger: discardLogger(), Clock: timex.NewFake()})
}

func frame(typ, connID string, data any) wsserver.InboundFrame {
	raw, _ := json.Marshal(data)
	return wsserver.InboundFrame{ConnectionID: connID, OrgID: "org-1", RunnerID: "rnr-1", Type: typ, ID: "d-1", Data: raw}
}

func okResult(data any) json.RawMessage {
	raw, _ := json.Marshal(data)
	return raw
}

func errResult(code daemon.ErrorCode, message string) *daemon.ErrorInfo {
	return &daemon.ErrorInfo{Code: code, Message: message}
}
