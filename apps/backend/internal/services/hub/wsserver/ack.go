package wsserver

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/protocol/daemon"
)

// Execution updates are sequenced: the daemon keeps each one until an ack
// covers its seq, and resends what is left after every welcome. An update the
// forwarder queues for the state writer (ErrAwaitApply) is acked only once
// the writer reports it applied (ReportDone), so a station restart can never
// lose an update the daemon has already dropped. One that needs no write, or
// can never apply (a resend would fail the same way), is done at once. The
// ack covers the longest run of done updates in arrival order, batched to one
// per ackDelay. Acks add no write of their own.

// ErrAwaitApply is what an InboundHandler returns for an execution:update it
// handed to the state writer: ack it only after Server.ReportDone.
var ErrAwaitApply = errors.New("wsserver: update awaits apply")

// handleUpdate forwards one execution:update and records its seq for the
// ack. A failed hand-off stops this connection's acks and closes it, so the
// daemon resends from the first update not yet acked.
func (s *Server) handleUpdate(ctx context.Context, conn *WSConn, env daemon.Envelope) {
	var head struct {
		Seq int64 `json:"seq"`
	}
	_ = json.Unmarshal(env.Data, &head)
	if !s.awaitApplied(ctx, conn) {
		s.logger.Warn("wsserver: no update applied for too long, closing so the daemon resends",
			"connId", conn.ID, "orgId", conn.OrgID, "seq", head.Seq)
		s.closeWith(conn, overloaded("the station isn't applying execution updates; send them again later"), "apply-stalled")
		return
	}
	err := s.forward(conn, InboundFrame{Type: env.Type, Data: env.Data})
	if err != nil && !errors.Is(err, ErrUnhandled) && !errors.Is(err, ErrAwaitApply) {
		s.logger.Warn("wsserver: execution update not handed off, closing so the daemon resends",
			"connId", conn.ID, "seq", head.Seq, "err", err)
		conn.ackBroken.Store(true)
		s.closeWith(conn, overloaded("the station couldn't store an execution update"), "handoff-failed")
		return
	}
	if head.Seq > 0 {
		queued := errors.Is(err, ErrAwaitApply)
		if queued {
			s.addUnapplied(conn.OrgID, 1)
		}
		conn.acks.received(head.Seq, !queued)
		conn.kickAck()
	}
}

// ReportDone records that the update seq of orgID's connectionID was
// applied, or, failed, that it couldn't be: then acks stop and the connection
// closes, so the daemon resends it later. Unknown connections (closed since)
// are ignored past the org's count; their daemon resends everything unacked.
func (s *Server) ReportDone(orgID, connectionID string, seq int64, failed bool) {
	s.addUnapplied(orgID, -1)
	conn := s.lookup(connectionID)
	if conn == nil {
		return
	}
	if failed {
		conn.ackBroken.Store(true)
		s.closeWith(conn, overloaded("the station couldn't apply an execution update; send it again later"), "apply-failed")
		return
	}
	if conn.acks.done(seq) {
		conn.kickAck()
	}
}

// maxUnapplied bounds one connection's updates queued for the scheduler and
// not applied yet. The work queue and its consumer are shared by every org,
// so a daemon sending updates faster than they apply would delay every
// other org's runs; past it, its read loop waits (the daemon keeps what isn't
// acked, so nothing is lost).
const maxUnapplied = 1024

// maxUnappliedPerOrg bounds the same across an org's connections, closed
// ones' included (their queued updates still apply): runners are unlimited
// and each holds many connections, so a per-connection cap alone lets one
// org queue millions of updates ahead of everyone else's.
const maxUnappliedPerOrg = 4096

// awaitApplied holds conn's read loop while it, or its org, has too many
// updates waiting to be applied. The daemon's pings sit unread meanwhile, so
// each wait refreshes lastReceivedMs: the silence is the station's own doing,
// and the watchdog must not close (and so make every daemon of a backed-up
// org reconnect and resend its whole backlog) a connection for it. For the
// same reason it sends an unprompted pong every heartbeat interval, or the
// daemon's own heartbeat timeout drops the connection.
//
// It reports false once maxApplyStall passes with nothing applied: done
// reports went missing (a lost one keeps conn's oldest update waiting for
// good), and holding on would wedge the connection forever, since the
// watchdog leaves it open while it waits.
func (s *Server) awaitApplied(ctx context.Context, conn *WSConn) bool {
	stalledSince, least := s.clock.Now(), -1
	lastPong := stalledSince
	for {
		held, org := conn.acks.pending(), s.orgUnapplied(conn.OrgID)
		if held < maxUnapplied && org < maxUnappliedPerOrg {
			return true
		}
		now := s.clock.Now()
		if least < 0 || held+org < least {
			stalledSince, least = now, held+org
		} else if now.Sub(stalledSince) >= maxApplyStall {
			return false
		}
		conn.lastReceivedMs.Store(now.UnixMilli())
		if now.Sub(lastPong) >= s.session.HeartbeatInterval {
			lastPong = now
			select {
			case conn.send <- pongFrame:
			default:
			}
		}
		t := s.clock.NewTimer(50 * time.Millisecond)
		select {
		case <-ctx.Done():
			t.Stop()
			return true
		case <-t.C():
		}
	}
}

// maxApplyStall is how long awaitApplied holds a read loop while no update
// applies: well past the report queue's redeliveries (5 x 30s), so only done
// reports that will never come trip it, not a slow scheduler.
const maxApplyStall = 5 * time.Minute

// addUnapplied moves orgID's count of updates queued and not applied yet. A
// done report that never arrives leaks one until the org's last connection
// goes (see remove).
func (s *Server) addUnapplied(orgID string, delta int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n := s.unapplied[orgID] + delta; n > 0 {
		s.unapplied[orgID] = n
	} else {
		delete(s.unapplied, orgID)
	}
}

func (s *Server) orgUnapplied(orgID string) int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.unapplied[orgID]
}

// ackState tracks which received updates are done, in arrival order.
type ackState struct {
	mu      sync.Mutex
	waiting []int64            // seqs awaiting apply, arrival order
	applied map[int64]struct{} // waiting seqs already done
	ready   int64              // every update up to here is done
}

// received records an update; done says it needs no apply.
func (a *ackState) received(seq int64, done bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if done && len(a.waiting) == 0 {
		a.ready = max(a.ready, seq)
		return
	}
	a.waiting = append(a.waiting, seq)
	if done {
		a.markLocked(seq)
	}
	a.drainLocked()
}

// done marks a waiting update applied; it reports whether that moved ready.
func (a *ackState) done(seq int64) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	before := a.ready
	a.markLocked(seq)
	a.drainLocked()
	return a.ready != before
}

func (a *ackState) markLocked(seq int64) {
	if a.applied == nil {
		a.applied = make(map[int64]struct{})
	}
	a.applied[seq] = struct{}{}
}

func (a *ackState) drainLocked() {
	for len(a.waiting) > 0 {
		head := a.waiting[0]
		if _, ok := a.applied[head]; !ok {
			return
		}
		delete(a.applied, head)
		a.waiting = a.waiting[1:]
		a.ready = max(a.ready, head)
	}
}

func (a *ackState) pending() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.waiting)
}

func (a *ackState) readySeq() int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.ready
}

// kickAck wakes the ack loop.
func (w *WSConn) kickAck() {
	select {
	case w.ackKick <- struct{}{}:
	default:
	}
}

// ackLoop sends at most one ack per ackDelay, and only after an update was
// applied, so an idle connection never wakes up for it.
func (s *Server) ackLoop(ctx context.Context, conn *WSConn) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-conn.ackKick:
		}
		timer := s.clock.NewTimer(s.ackDelay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C():
		}
		s.flushAck(conn)
	}
}

// flushAck queues ack{seq} for the highest applied seq not acked yet.
func (s *Server) flushAck(conn *WSConn) {
	frame, prev, seq := conn.takeAck()
	if frame == nil {
		return
	}
	if err := s.enqueue(conn.ID, frame); err != nil {
		s.logger.Debug("wsserver: send ack", "connId", conn.ID, "err", err)
		// Not sent: un-mark it and try again after the next ackDelay, or a
		// connection that goes idle never acks its last updates and the
		// daemon holds (and later resends) them. A newer ack taken meanwhile
		// covers this one, so the swap then does nothing.
		if conn.ackSent.CompareAndSwap(seq, prev) {
			conn.kickAck()
		}
	}
}

// takeAck returns the ack frame covering every applied update not acked yet,
// nil when there is none (or acks stopped), and marks it sent: ackSent moves
// from prev to seq. Acks only ever grow on a connection.
func (w *WSConn) takeAck() (frame []byte, prev, seq int64) {
	if w.ackBroken.Load() {
		return nil, 0, 0
	}
	seq = w.acks.readySeq()
	for {
		prev = w.ackSent.Load()
		if seq <= prev {
			return nil, 0, 0
		}
		if w.ackSent.CompareAndSwap(prev, seq) {
			break
		}
	}
	frame, _ = encodeFrame(daemon.Envelope{Type: daemon.TypeAck}, daemon.Ack{Seq: seq})
	return frame, prev, seq
}
