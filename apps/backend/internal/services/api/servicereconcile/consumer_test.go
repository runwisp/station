package servicereconcile

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/eventbus"
	"github.com/runwisp/station-backend/internal/platform/wire"
)

type recReapplier struct {
	delay   time.Duration // each reapply takes this long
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
	time.Sleep(r.delay)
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
	if err := c.handle(t.Context(), core.InboundMessage{Topic: msg.TopicRunnerConnected("org-1", "rnr-1"), Data: data}); err != nil {
		t.Fatal(err)
	}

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
	if err := c.handle(t.Context(), core.InboundMessage{Topic: msg.TopicRunnerDisconnected("org-1", "rnr-1"), Data: data}); err != nil {
		t.Fatal(err)
	}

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
	if err := c.handle(t.Context(), core.InboundMessage{Topic: msg.TopicRunnerInventory("org-1", "rnr-1"), Data: data}); err != nil {
		t.Fatal(err)
	}

	re.mu.Lock()
	defer re.mu.Unlock()
	if len(re.calls) != 0 || len(re.removes) != 1 || !slices.Equal(re.removes[0], []string{"org-1", "rnr-1", "c-2", "svc-1"}) {
		t.Fatalf("calls = %+v, removes = %+v, want one remove pass for c-2", re.calls, re.removes)
	}
}

// A fleet reconnecting at once loses no .connected event, however far the
// consumer falls behind: they wait in the queue, past any mailbox.
func TestRun_FleetReconnectReappliesEveryRunner(t *testing.T) {
	bus := eventbus.Open(discardLogger())
	defer bus.Close()
	re := &recReapplier{delay: 100 * time.Microsecond}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() { _ = New(bus, re, discardLogger()).Run(ctx) }()
	time.Sleep(20 * time.Millisecond) // consuming before the burst
	const runners = 1000
	for i := range runners {
		id := fmt.Sprint("rnr-", i)
		if err := bus.Publisher().Publish(t.Context(), msg.TopicRunnerConnected("org-1", id), msg.RunnerConnectedEvent{OrgID: "org-1", RunnerID: id}); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		re.mu.Lock()
		n := len(re.calls)
		re.mu.Unlock()
		if n == runners {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("reapplied %d of %d runners", n, runners)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func discardLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// An .env_changed event re-applies the runner's services on all its daemons.
func TestHandle_EnvChangedReappliesOnEveryDaemon(t *testing.T) {
	re := &recReapplier{}
	c := New(nil, re, nil)

	data := mustEncode(t, msg.RunnerEnvChangedEvent{OrgID: "org-1", RunnerID: "rnr-1"})
	if err := c.handle(t.Context(), core.InboundMessage{Topic: msg.TopicRunnerEnvChanged("org-1", "rnr-1"), Data: data}); err != nil {
		t.Fatal(err)
	}

	re.mu.Lock()
	defer re.mu.Unlock()
	if len(re.calls) != 1 || re.calls[0] != [3]string{"org-1", "rnr-1", ""} {
		t.Fatalf("calls = %+v, want one (org-1, rnr-1, all daemons)", re.calls)
	}
}
