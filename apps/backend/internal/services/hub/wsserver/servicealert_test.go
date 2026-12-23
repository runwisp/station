package wsserver

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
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
	srv := New(Config{Registry: reg.ConnectionRegistry, Logger: slog.New(slog.DiscardHandler), Clock: clock})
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
		statusFrame("B", "running"), // recovered: ALL-CLEAR
		statusFrame("B", "fatal"),   // fatal again within the gap: no alert
		statusFrame("B", "running"), // recovered, but nothing alerted: silent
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
	if len(*forwarded) != 3 || !strings.Contains((*forwarded)[1], `"running"`) {
		t.Fatalf("forwarded %v, want fatal, all-clear, fatal", *forwarded)
	}
	var alert daemon.ServiceStatus
	if err := json.Unmarshal([]byte((*forwarded)[0]), &alert); err != nil || alert.TaskID != "B" {
		t.Fatalf("alert payload = %s (%v)", (*forwarded)[0], err)
	}
	if len(reg.svcStatus) != len(frames)-1 || reg.svcStatus[0].TaskID != (domain.ServiceRef{TaskID: "A"}).Key() {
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
		serviceStates: map[string]string{"id:A": "running", "id:B": "running"}}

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

// A status whose task name, state or frame is oversized is dropped, and an
// instance carrying a malformed run ID is left out.
func TestServer_ServiceStatusSizeBounded(t *testing.T) {
	srv, reg, _ := alertHarness(timex.System())
	conn := &WSConn{ID: "c1", OrgID: "org-1", RunnerID: "rnr-1", ConnectedAt: time.Now()}
	long := strings.Repeat("x", maxServiceFieldLen+1)
	for _, f := range [][]byte{
		statusFrame(long, "running"),
		statusFrame("svc", long),
		fmt.Appendf(nil, `{"type":"service:status","data":{"taskId":"svc","state":"running","pad":%q}}`, strings.Repeat("x", maxServiceStatusBytes)),
	} {
		srv.handleFrame(context.Background(), conn, f)
	}
	if len(reg.svcStatus) != 0 {
		t.Fatalf("recorded oversized statuses: %d", len(reg.svcStatus))
	}
	srv.handleFrame(context.Background(), conn, []byte(`{"type":"service:status","data":{"taskId":"svc","state":"running","instances":[{"instance":0,"state":"running","executionId":"../x"},{"instance":1,"state":"restarting","executionId":"01JH8Z6Q4V3N2M1K0P9R8S7T6W"}]}}`))
	if len(reg.svcStatus) != 1 || len(reg.svcStatus[0].Instances) != 1 || reg.svcStatus[0].Instances[0].Index != 1 {
		t.Fatalf("recorded %+v, want only instance 1", reg.svcStatus)
	}
	// The counts come from every instance reported, the dropped one included.
	if st := reg.svcStatus[0]; st.DesiredInstances != 2 || st.RunningInstances != 1 {
		t.Fatalf("counts = %d desired, %d running; want 2, 1", st.DesiredInstances, st.RunningInstances)
	}
}

// A daemon flipping services in and out of fatal can't queue notifications
// faster than maxAlertsPerMinute per connection, plus one all-clear per
// alert.
func TestServer_ServiceAlertsCappedPerConnection(t *testing.T) {
	clock := timex.NewFakeAt(time.UnixMilli(1_700_000_000_000))
	srv, _, forwarded := alertHarness(clock)
	conn := &WSConn{ID: "c1", OrgID: "org-1", RunnerID: "rnr-1", ConnectedAt: clock.Now()}
	for round := range 3 {
		for i := range maxAlertsPerMinute * 2 {
			task := fmt.Sprintf("svc-%d", i)
			srv.handleFrame(context.Background(), conn, statusFrame(task, "running"))
			srv.handleFrame(context.Background(), conn, statusFrame(task, "fatal"))
		}
		alerts := 0
		for _, f := range *forwarded {
			if strings.Contains(f, `"fatal"`) {
				alerts++
			}
		}
		if want := maxAlertsPerMinute * (round + 1); alerts != want || len(*forwarded)-alerts != maxAlertsPerMinute*round {
			t.Fatalf("round %d: forwarded %d alerts and %d all-clears, want %d and %d",
				round, alerts, len(*forwarded)-alerts, want, maxAlertsPerMinute*round)
		}
		clock.Advance(time.Minute)
	}
}

// A removed service is forgotten on the connection: it's recorded as removed,
// raises no alert, and coming back fatal is a first sighting again.
func TestServer_ServiceRemovedForgotten(t *testing.T) {
	clock := timex.NewFakeAt(time.UnixMilli(1_700_000_000_000))
	srv, reg, forwarded := alertHarness(clock)
	conn := &WSConn{ID: "c1", OrgID: "org-1", RunnerID: "rnr-1", ConnectedAt: clock.Now()}
	for _, f := range [][]byte{statusFrame("B", "running"), statusFrame("B", "removed"), statusFrame("B", "fatal")} {
		srv.handleFrame(context.Background(), conn, f)
	}
	if len(*forwarded) != 0 || len(conn.serviceStates) != 1 || reg.svcStatus[1].State != "removed" {
		t.Fatalf("forwarded %v, states %v, recorded %+v", *forwarded, conn.serviceStates, reg.svcStatus)
	}
}

// A status names its service by exactly one of taskId and taskName; any other
// is dropped, and the two kinds never share a key.
func TestServer_ServiceStatusRef(t *testing.T) {
	clock := timex.NewFakeAt(time.UnixMilli(1_700_000_000_000))
	srv, reg, _ := alertHarness(clock)
	conn := &WSConn{ID: "c1", OrgID: "org-1", RunnerID: "rnr-1", ConnectedAt: clock.Now()}
	for _, data := range []string{
		`{"taskId":"web","taskName":"web","state":"running","instances":[]}`,
		`{"state":"running","instances":[]}`,
		`{"taskName":"web","state":"running","instances":[]}`,
		`{"taskId":"web","state":"fatal","instances":[]}`,
	} {
		srv.handleFrame(context.Background(), conn, []byte(`{"type":"service:status","data":`+data+`}`))
	}
	if len(reg.svcStatus) != 2 || reg.svcStatus[0].TaskID != "name:web" || reg.svcStatus[1].TaskID != "id:web" {
		t.Fatalf("recorded %+v", reg.svcStatus)
	}
}
