package eventbus

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/core"
)

// coreBus is the in-memory best-effort layer: fan-out + named-group delivery
// and request/reply. Each subscription owns a buffered channel drained by a
// dedicated goroutine, so a slow handler never blocks the publisher (a full
// buffer drops, standard slow-consumer semantics). Lifetimes are bound to the
// ctx passed at subscribe time.
type coreBus struct {
	mu       sync.Mutex
	subs     []*subscription
	repliers []*replierSub
	rr       map[string]uint64 // per-group round-robin counters
}

// subBuffer is each subscription's mailbox depth. Channel buffers are
// allocated up front (48 bytes per slot), so 4096 cost ~200KB per subscription
// whether or not anything ever queued. 256 still absorbs a live-log or SSE
// burst (each message is already a batch of lines); a handler that falls
// further behind than that drops, the standard slow-consumer semantics.
const subBuffer = 256

type subscription struct {
	tokens  []string
	queue   string
	handler core.MessageHandler
	ch      chan core.InboundMessage
}

type replierSub struct {
	tokens  []string
	queue   string
	handler core.ReplyHandler
}

func newCoreBus() *coreBus {
	return &coreBus{rr: make(map[string]uint64)}
}

// subscribe registers a best-effort subscription removed when ctx is done.
func (c *coreBus) subscribe(ctx context.Context, topic, queue string, handler core.MessageHandler) error {
	if topic == "" || handler == nil {
		return errors.New("eventbus: subscribe needs topic and handler")
	}
	sub := &subscription{
		tokens:  tokens(topic),
		queue:   queue,
		handler: handler,
		ch:      make(chan core.InboundMessage, subBuffer),
	}
	c.mu.Lock()
	c.subs = append(c.subs, sub)
	c.mu.Unlock()

	go func() {
		for {
			select {
			case <-ctx.Done():
				c.removeSub(sub)
				return
			case m := <-sub.ch:
				_ = recovered(m.Topic, func() error { sub.handler(m); return nil })
			}
		}
	}()
	return nil
}

// recovered runs one message's handler, turning a panic into an error logged
// with its stack: one bad message must not take the whole station down. A
// queued message then counts as failed and is redelivered (up to MaxDeliver).
func recovered(topic string, fn func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("eventbus: handler panicked", "topic", topic, "panic", r, "stack", string(debug.Stack()))
			err = fmt.Errorf("eventbus: handler for %s panicked: %v", topic, r)
		}
	}()
	return fn()
}

func (c *coreBus) removeSub(target *subscription) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, s := range c.subs {
		if s == target {
			c.subs = append(c.subs[:i], c.subs[i+1:]...)
			return
		}
	}
}

// deliver fans a published message out to matching subscribers: every
// ungrouped subscriber, plus one (round-robin) member of each matching named
// group, so a group handles each message once.
func (c *coreBus) deliver(topic string, data []byte) {
	topicTokens := tokens(topic)
	c.mu.Lock()
	var targets []*subscription
	groups := map[string][]*subscription{}
	for _, s := range c.subs {
		if !match(topicTokens, s.tokens) {
			continue
		}
		if s.queue == "" {
			targets = append(targets, s)
		} else {
			groups[s.queue] = append(groups[s.queue], s)
		}
	}
	for q, members := range groups {
		idx := int(c.rr[q] % uint64(len(members)))
		c.rr[q]++
		targets = append(targets, members[idx])
	}
	c.mu.Unlock()

	msg := core.InboundMessage{Topic: topic, Data: data}
	for _, s := range targets {
		select {
		case s.ch <- msg:
		default:
			// Mailbox full → drop (slow-consumer semantics). Best-effort
			// topics are reconciled by timeout elsewhere.
		}
	}
}

// subscribeReply registers a request responder removed when ctx is done.
func (c *coreBus) subscribeReply(ctx context.Context, topic, queue string, handler core.ReplyHandler) error {
	if topic == "" || queue == "" || handler == nil {
		return errors.New("eventbus: reply subscribe needs topic, queue, handler")
	}
	r := &replierSub{tokens: tokens(topic), queue: queue, handler: handler}
	c.mu.Lock()
	c.repliers = append(c.repliers, r)
	c.mu.Unlock()

	go func() {
		<-ctx.Done()
		c.mu.Lock()
		defer c.mu.Unlock()
		for i, x := range c.repliers {
			if x == r {
				c.repliers = append(c.repliers[:i], c.repliers[i+1:]...)
				return
			}
		}
	}()
	return nil
}

// request dispatches to one matching responder and waits for its reply, bounded
// by timeout and ctx. Returns an error if no responder is registered
// (no-responders).
func (c *coreBus) request(ctx context.Context, topic string, data []byte, timeout time.Duration) ([]byte, error) {
	topicTokens := tokens(topic)
	c.mu.Lock()
	var chosen *replierSub
	groups := map[string][]*replierSub{}
	for _, r := range c.repliers {
		if match(topicTokens, r.tokens) {
			groups[r.queue] = append(groups[r.queue], r)
		}
	}
	for q, members := range groups {
		idx := int(c.rr["reply:"+q] % uint64(len(members)))
		c.rr["reply:"+q]++
		chosen = members[idx]
		break // a request expects a single reply
	}
	c.mu.Unlock()

	if chosen == nil {
		return nil, errors.New("eventbus: no responders for " + topic)
	}

	type result struct {
		data []byte
		err  error
	}
	resCh := make(chan result, 1)
	go func() {
		var r []byte
		e := recovered(topic, func() (err error) {
			r, err = chosen.handler(core.InboundMessage{Topic: topic, Data: data})
			return err
		})
		resCh <- result{r, e}
	}()

	reqCtx := ctx
	if timeout > 0 {
		var cancel context.CancelFunc
		reqCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	select {
	case <-reqCtx.Done():
		return nil, reqCtx.Err()
	case res := <-resCh:
		if res.err != nil {
			return nil, res.err
		}
		if len(res.data) == 0 {
			return nil, errors.New("eventbus: empty reply for " + topic)
		}
		return res.data, nil
	}
}
