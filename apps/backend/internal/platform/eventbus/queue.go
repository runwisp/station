package eventbus

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/core"
)

// workQueue is the in-memory at-least-once queue for the two queued topic
// sets (the dispatch queue and the notification queue). Every queued message
// is one entry; a consumer claims the oldest visible entry matching its
// FilterTopic, and ack removes it (work-queue semantics). Because the two
// consumer filters never overlap, a single shared slice needs no partitioning:
// the FilterTopic match alone routes each message.
//
// It is deliberately NOT persisted. The whole station runs in one process,
// so a crash takes down every module at once. On restart the scheduler's
// recovery machinery (wake-index rebuild from the DB, periodic concurrency
// sync, expectedTerminalBy reconciliation) re-derives any in-flight work, so a
// lossy queue stays correct for free.
type workQueue struct {
	mu     sync.Mutex
	seq    int64
	msgs   []*qMessage
	bells  map[*doorbell]struct{}
	logger *slog.Logger
	// claims counts claim() calls; a test reads it to assert an idle consumer
	// loop stays quiescent (does not spin re-scanning an empty queue).
	claims int64
	// now is overridable so tests can drive AckWait redelivery deterministically.
	now func() time.Time
	// maxPerTopic, when > 0, caps the entries queued on any one topic; a
	// publish past it is dropped. queued counts them.
	maxPerTopic int
	queued      map[string]int
	// maxLeasedPerTopic, when > 0, caps the entries of any one topic leased
	// to consumers at once, so one topic's slow handlers can't occupy every
	// consumer loop. leased counts them.
	maxLeasedPerTopic int
	leased            map[string]int
}

// qMessage is one queued entry. visibleAt defers (re)delivery: a nak parks the
// entry for AckWait (the redelivery delay), so a persistently-failing handler
// backs off instead of spinning to MaxDeliver.
type qMessage struct {
	seq          int64
	topic        string
	data         []byte
	numDelivered int
	inflight     bool
	visibleAt    time.Time
	createdAt    time.Time
}

func newWorkQueue(logger *slog.Logger) *workQueue {
	return &workQueue{
		bells:  make(map[*doorbell]struct{}),
		queued: make(map[string]int),
		leased: make(map[string]int),
		logger: logger,
		now:    func() time.Time { return time.Now().UTC() },
	}
}

// doorbell is one running consumer's wake-up: a 1-slot channel rung only for
// topics its filter matches. With one shared bell, a publish could wake the
// wrong consumer while the right one slept until its next tick.
type doorbell struct {
	filter []string
	ch     chan struct{}
}

func (q *workQueue) addBell(filter []string) *doorbell {
	b := &doorbell{filter: filter, ch: make(chan struct{}, 1)}
	q.mu.Lock()
	q.bells[b] = struct{}{}
	q.mu.Unlock()
	return b
}

func (q *workQueue) removeBell(b *doorbell) {
	q.mu.Lock()
	delete(q.bells, b)
	q.mu.Unlock()
}

// ringLocked wakes, without blocking, every consumer whose filter matches
// topic. Caller holds q.mu.
func (q *workQueue) ringLocked(topic string) {
	st := tokens(topic)
	for b := range q.bells {
		if match(st, b.filter) {
			select {
			case b.ch <- struct{}{}:
			default:
			}
		}
	}
}

// publish appends a message and wakes the consumers it is for.
func (q *workQueue) publish(topic string, data []byte) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.maxPerTopic > 0 && q.queued[topic] >= q.maxPerTopic {
		q.logger.Warn("eventbus: topic backlog full, dropping message", "topic", topic, "queued", q.queued[topic])
		return
	}
	q.seq++
	q.queued[topic]++
	q.msgs = append(q.msgs, &qMessage{seq: q.seq, topic: topic, data: data, createdAt: q.now()})
	q.ringLocked(topic)
}

// forgetLocked uncounts a removed entry. Caller holds q.mu.
func (q *workQueue) forgetLocked(m *qMessage) {
	if q.queued[m.topic]--; q.queued[m.topic] <= 0 {
		delete(q.queued, m.topic)
	}
	q.releaseLocked(m)
}

// releaseLocked ends m's lease, if it has one. Caller holds q.mu.
func (q *workQueue) releaseLocked(m *qMessage) {
	if !m.inflight {
		return
	}
	m.inflight = false
	if q.leased[m.topic]--; q.leased[m.topic] <= 0 {
		delete(q.leased, m.topic)
	}
}

// nextVisible reports how long until the earliest parked (nak'd, not in-flight)
// entry matching filter becomes claimable; ok=false when none is parked.
func (q *workQueue) nextVisible(filter []string) (wait time.Duration, ok bool) {
	now := q.now()
	q.mu.Lock()
	defer q.mu.Unlock()
	var earliest time.Time
	for _, m := range q.msgs {
		if m.inflight || m.visibleAt.IsZero() || !match(tokens(m.topic), filter) {
			continue
		}
		if !ok || m.visibleAt.Before(earliest) {
			earliest, ok = m.visibleAt, true
		}
	}
	return max(earliest.Sub(now), 0), ok
}

// claimed is an entry leased to a consumer.
type claimed struct {
	seq          int64
	topic        string
	data         []byte
	numDelivered int
}

// claim leases up to batch visible entries whose topic matches filterTokens,
// in enqueue order, marking each in-flight and bumping its delivery count.
func (q *workQueue) claim(filterTokens []string, batch int) []claimed {
	if batch <= 0 {
		batch = 1
	}
	now := q.now()
	q.mu.Lock()
	defer q.mu.Unlock()
	q.claims++
	var out []claimed
	for _, m := range q.msgs {
		if len(out) >= batch {
			break
		}
		if m.inflight || now.Before(m.visibleAt) {
			continue
		}
		if !match(tokens(m.topic), filterTokens) {
			continue
		}
		if q.maxLeasedPerTopic > 0 && q.leased[m.topic] >= q.maxLeasedPerTopic {
			continue
		}
		m.inflight = true
		q.leased[m.topic]++
		m.numDelivered++
		out = append(out, claimed{seq: m.seq, topic: m.topic, data: m.data, numDelivered: m.numDelivered})
	}
	return out
}

// claimCount returns how many times claim() has run (test-only probe).
func (q *workQueue) claimCount() int64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.claims
}

// ack removes an acknowledged message from the queue.
func (q *workQueue) ack(seq int64) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for i, m := range q.msgs {
		if m.seq == seq {
			q.forgetLocked(m)
			q.msgs = append(q.msgs[:i], q.msgs[i+1:]...)
			return
		}
	}
}

// redeliver parks a nak'd message for ackWait, then makes it visible again. It
// rings the matching consumers so an idle sibling arms its redelivery timer.
func (q *workQueue) redeliver(seq int64, ackWait time.Duration) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, m := range q.msgs {
		if m.seq == seq {
			q.releaseLocked(m)
			if ackWait > 0 {
				m.visibleAt = q.now().Add(ackWait)
			}
			q.ringLocked(m.topic)
			return
		}
	}
}

// reapOlderThan drops messages past their max age (queueMaxAge). It is
// the backstop for a topic that no consumer ever drains.
func (q *workQueue) reapOlderThan(maxAge time.Duration) {
	cutoff := q.now().Add(-maxAge)
	q.mu.Lock()
	defer q.mu.Unlock()
	kept := q.msgs[:0]
	for _, m := range q.msgs {
		if m.createdAt.Before(cutoff) {
			q.forgetLocked(m)
			continue
		}
		kept = append(kept, m)
	}
	q.msgs = kept
}

// queueMaxAge is the 24h max age applied to both queued topic sets.
const queueMaxAge = 24 * time.Hour

// queueConsumer is a single Run-loop draining entries matching its filter.
type queueConsumer struct {
	q            *workQueue
	cfg          core.QueueConsumerConfig
	filterTokens []string
}

// Run drains matching messages until ctx is done. It claims in batches, acks on
// success, drops after MaxDeliver, and re-queues otherwise, then sleeps on its
// own doorbell, plus a timer only while a nak'd entry is parked for AckWait.
func (c *queueConsumer) Run(ctx context.Context, handler core.QueueHandler) error {
	// Registered before the first drain, so a publish racing the drain still
	// leaves the bell rung for the wait below.
	bell := c.q.addBell(c.filterTokens)
	defer c.q.removeBell(bell)
	for {
		if ctx.Err() != nil {
			return nil
		}
		if c.drainOnce(ctx, handler) > 0 {
			continue // more may be queued; drain until a claim comes back empty
		}
		var retry <-chan time.Time // nil (blocks forever) unless a nak is parked
		if wait, ok := c.q.nextVisible(c.filterTokens); ok {
			retry = time.After(wait) // collectable once abandoned (Go 1.23+)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-bell.ch:
		case <-retry:
		}
	}
}

// drainOnce claims one batch and processes it, returning how many it handled.
func (c *queueConsumer) drainOnce(ctx context.Context, handler core.QueueHandler) int {
	batch := c.q.claim(c.filterTokens, c.cfg.Batch)
	for _, m := range batch {
		herr := recovered(m.topic, func() error {
			return handler(ctx, core.InboundMessage{
				Topic:        m.topic,
				Data:         m.data,
				NumDelivered: m.numDelivered,
			})
		})
		switch {
		case herr == nil:
			c.q.ack(m.seq)
		case c.cfg.MaxDeliver > 0 && m.numDelivered >= c.cfg.MaxDeliver:
			// Exhausted redeliveries: drop (the dead-letter) and log it.
			c.q.logger.Warn("eventbus: message exceeded MaxDeliver, dropping",
				"consumer", c.cfg.Consumer, "topic", m.topic,
				"deliveries", m.numDelivered, "err", herr)
			c.q.ack(m.seq)
		default:
			c.q.redeliver(m.seq, c.cfg.AckWait)
		}
	}
	return len(batch)
}
