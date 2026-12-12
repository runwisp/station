package taskmgmt

import (
	"context"
	"sync"
	"time"
)

// maxConcurrentSyncs bounds the tasks:sync transactions running at once and
// syncTimeout each one, wait for its turn included (the hub stops waiting
// after relayTimeout, also 15s, and the daemon asks again). The hub gives up
// on a reply without cancelling the handler, so without them a daemon
// re-sending a 10,000-task sync every few seconds stacks up serializable
// transactions until the org pool, shared by every org, is gone.
// An org runs one sync at a time, so one org's flood can't hold every slot
// and keep the other orgs' daemons waiting.
const (
	maxConcurrentSyncs = 4
	syncTimeout        = 15 * time.Second
)

// syncGate queues syncs for their org's turn and then a station-wide slot,
// so a runner fleet of one org connecting at once is synced one by one
// instead of all but one being refused.
type syncGate struct {
	slots chan struct{}
	mu    sync.Mutex
	orgs  map[string]*orgTurn
}

// orgTurn is one org's single sync slot and the syncs holding or awaiting it.
type orgTurn struct {
	slot chan struct{}
	refs int
}

func newSyncGate(n int) *syncGate {
	return &syncGate{slots: make(chan struct{}, n), orgs: map[string]*orgTurn{}}
}

// enter waits until org's sync may run, or ctx ends. leave must be called
// once the sync is done.
func (g *syncGate) enter(ctx context.Context, org string) (leave func(), err error) {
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
