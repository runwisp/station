package servicereconcile

import (
	"context"
	"slices"
	"sync"
	"testing"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/wire"
)

type recReapplier struct {
	mu      sync.Mutex
	calls   [][3]string // {orgID, runnerID, connID}
	removes [][]string  // held, per RemoveDroppedServices call
}

func (r *recReapplier) RemoveDroppedServices(_ context.Context, orgID, runnerID, connID string, held []string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.removes = append(r.removes, append([]string{orgID, runnerID, connID}, held...))
	return nil
}

func (r *recReapplier) ReapplyServices(_ context.Context, orgID, runnerID, connID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, [3]string{orgID, runnerID, connID})
	return nil
}

func mustEncode(t *testing.T, v any) []byte {
	t.Helper()
	b, err := wire.Encode(v)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	return b
}

// A .connected event re-applies the runner's services to the daemon that connected.
func TestHandle_ConnectedReappliesServices(t *testing.T) {
	re := &recReapplier{}
	c := New(nil, re, nil)

	data := mustEncode(t, msg.RunnerConnectedEvent{OrgID: "org-1", RunnerID: "rnr-1", ConnectionID: "c-2"})
	c.handle(core.InboundMessage{Topic: msg.TopicRunnerConnected("org-1", "rnr-1"), Data: data})

	re.mu.Lock()
	defer re.mu.Unlock()
	if len(re.calls) != 1 || re.calls[0] != [3]string{"org-1", "rnr-1", "c-2"} {
		t.Fatalf("calls = %+v, want one (org-1, rnr-1, c-2)", re.calls)
	}
}

// A .disconnected event on the same filter is ignored: nothing to re-assert.
func TestHandle_DisconnectedIgnored(t *testing.T) {
	re := &recReapplier{}
	c := New(nil, re, nil)

	data := mustEncode(t, msg.RunnerDisconnectedEvent{OrgID: "org-1", RunnerID: "rnr-1"})
	c.handle(core.InboundMessage{Topic: msg.TopicRunnerDisconnected("org-1", "rnr-1"), Data: data})

	re.mu.Lock()
	defer re.mu.Unlock()
	if len(re.calls) != 0 {
		t.Fatalf("disconnected must be ignored, got %+v", re.calls)
	}
}

// An .inventory event (the daemon's hello) removes, on that connection, the
// declared services the station no longer has.
func TestHandle_InventoryRemovesDroppedServices(t *testing.T) {
	re := &recReapplier{}
	c := New(nil, re, nil)

	data := mustEncode(t, msg.RunnerInventoryEvent{OrgID: "org-1", RunnerID: "rnr-1", ConnectionID: "c-2", Services: []string{"svc-1"}})
	c.handle(core.InboundMessage{Topic: msg.TopicRunnerInventory("org-1", "rnr-1"), Data: data})

	re.mu.Lock()
	defer re.mu.Unlock()
	if len(re.calls) != 0 || len(re.removes) != 1 || !slices.Equal(re.removes[0], []string{"org-1", "rnr-1", "c-2", "svc-1"}) {
		t.Fatalf("calls = %+v, removes = %+v, want one remove pass for c-2", re.calls, re.removes)
	}
}
