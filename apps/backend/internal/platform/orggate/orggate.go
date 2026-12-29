// Package orggate limits how much database work organizations can have running
// at once.
package orggate

import (
	"context"
	"sync"
)

// Gate queues work for its org's turn and then a station-wide slot, so a runner
// fleet of one org connecting at once is served one by one instead of all but
// one being refused, and never holds more than one slot.
type Gate struct {
	slots chan struct{}
	mu    sync.Mutex
	orgs  map[string]*orgTurn
}

// orgTurn is one org's single slot and the work holding or awaiting it.
type orgTurn struct {
	slot chan struct{}
	refs int
}

// New returns a Gate with n station-wide slots.
func New(n int) *Gate {
	return &Gate{slots: make(chan struct{}, n), orgs: map[string]*orgTurn{}}
}

// Enter waits until org's work may run, or ctx ends. leave must be called once
// it is done.
func (g *Gate) Enter(ctx context.Context, org string) (leave func(), err error) {
	g.mu.Lock()
	t := g.orgs[org]
	if t == nil {
		t = &orgTurn{slot: make(chan struct{}, 1)}
		g.orgs[org] = t
	}
	t.refs++
	g.mu.Unlock()
	drop := func() {
		g.mu.Lock()
		if t.refs--; t.refs == 0 {
			delete(g.orgs, org)
		}
		g.mu.Unlock()
	}
	select {
	case t.slot <- struct{}{}:
	case <-ctx.Done():
		drop()
		return nil, ctx.Err()
	}
	select {
	case g.slots <- struct{}{}:
	case <-ctx.Done():
		<-t.slot
		drop()
		return nil, ctx.Err()
	}
	return func() { <-g.slots; <-t.slot; drop() }, nil
}
