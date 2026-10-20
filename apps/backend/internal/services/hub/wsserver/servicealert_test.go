package wsserver

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/protocol/daemon"
)

func statusFrame(task, state string) []byte {
	return fmt.Appendf(nil, `{"type":"service:status","data":{"taskId":%q,"state":%q,"instances":[]}}`, task, state)
}

// alertHarness feeds frames straight to handleFrame and collects the
// service:status alerts forwarded. Connection c1 of org-1/rnr-1 is live in
// its registry, so the statuses it reports are kept.
func alertHarness(clock timex.Clock) (*Server, *recordingRegistry, *[]string) {
	reg := newRecordingRegistry()
	_ = reg.Register(context.Background(), domain.RunnerConnection{ID: "c1", OrgID: "org-1", RunnerID: "rnr-1"})
	srv := New(Config{Registry: reg.ConnectionRegistry, Logger: discardLogger(), Clock: clock})
	var forwarded []string
	srv.SetInboundHandler(func(f InboundFrame) error {
		if f.Type == daemon.TypeServiceStatus {
			forwarded = append(forwarded, string(f.Data))
		}
		return nil
	})
	return srv, reg, &forwarded
}

// A service:status alerts only when it moves a service INTO fatal on this
// socket: not on the first sighting, not on a repeat, and again after the
// service left fatal and re-entered it, once serviceAlertGap has passed.
// Every snapshot is recorded.
func TestServer_ServiceFatalTransitionForwardedOnce(t *testing.T) {
	clock := timex.NewFakeAt(time.UnixMilli(1_700_000_000_000))
	srv, reg, forwarded := alertHarness(clock)
	conn := &WSConn{ID: "c1", OrgID: "org-1", RunnerID: "rnr-1", ConnectedAt: clock.Now()}
	frames := [][]byte{
		statusFrame("A", "fatal"),   // first sighting already fatal: no alert
		statusFrame("B", "running"), //
		statusFrame("B", "fatal"),   // running -> fatal: ALERT
		statusFrame("B", "fatal"),   // resend while fatal: no alert
		statusFrame("B", "running"), // recovered
		statusFrame("B", "fatal"),   // fatal again within the gap: no alert
		statusFrame("B", "running"), // recovered
		nil,                         // serviceAlertGap passes
		statusFrame("B", "fatal"),   // fatal again: ALERT
	}
	for _, f := range frames {
		if f == nil {
			clock.Advance(serviceAlertGap)
			continue
		}
		srv.handleFrame(context.Background(), conn, f)
	}
	if len(*forwarded) != 2 {
		t.Fatalf("forwarded %d fatal transitions, want 2: %v", len(*forwarded), *forwarded)
	}
	var alert daemon.ServiceStatus
	if err := json.Unmarshal([]byte((*forwarded)[0]), &alert); err != nil || alert.TaskID != "B" {
		t.Fatalf("alert payload = %s (%v)", (*forwarded)[0], err)
	}
	if len(reg.svcStatus) != len(frames)-1 || reg.svcStatus[0].TaskID != "A" {
		t.Fatalf("recorded %+v", reg.svcStatus)
	}
}

// A daemon that just connected starts its services, which pass through
// degraded on the way to running: no alert for that. A service still degraded
// when the startup grace ends alerts then, once.
func TestServer_DegradedHeldThroughStartupGrace(t *testing.T) {
	clock := timex.NewFakeAt(time.UnixMilli(1_700_000_000_000))
	srv, _, forwarded := alertHarness(clock)
	ctx := context.Background()
	conn := &WSConn{ID: "c1", OrgID: "org-1", RunnerID: "rnr-1", ConnectedAt: clock.Now(),
		serviceStates: map[string]string{"A": "running", "B": "running"}}

	for _, f := range [][]byte{
		statusFrame("A", "degraded"), statusFrame("B", "degraded"),
		statusFrame("A", "running"), // A came up
		statusFrame("A", "degraded"), statusFrame("A", "running"),
	} {
		srv.handleFrame(ctx, conn, f)
	}
	if len(*forwarded) != 0 {
		t.Fatalf("alerted during the startup grace: %v", *forwarded)
	}

	clock.Advance(serviceStartupGrace)
	srv.handleFrame(ctx, conn, []byte(`{"type":"ping"}`))
	srv.handleFrame(ctx, conn, []byte(`{"type":"ping"}`))
	if len(*forwarded) != 1 || !strings.Contains((*forwarded)[0], `"B"`) {
		t.Fatalf("after the grace forwarded %v, want B's degraded alert once", *forwarded)
	}

	// Past the grace a new degraded edge alerts at once.
	srv.handleFrame(ctx, conn, statusFrame("A", "degraded"))
	if len(*forwarded) != 2 {
		t.Fatalf("forwarded %d, want A's degraded alert after the grace", len(*forwarded))
	}
}

