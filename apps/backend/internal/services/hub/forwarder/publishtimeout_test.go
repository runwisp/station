package forwarder

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/protocol/daemon"
	"github.com/runwisp/station-backend/internal/services/hub/wsserver"
	"github.com/runwisp/station-backend/internal/testutil/pubrec"
)

// blockingPublisher never returns until its publish ctx is cancelled, standing
// in for a wedged event bus.
type blockingPublisher struct{}

func (blockingPublisher) Publish(ctx context.Context, _ string, _ any) error {
	<-ctx.Done()
	return ctx.Err()
}

// TestPublishTimeout_StalledBusDoesNotHangReadLoop pins the reliability
// guarantee: OnInbound runs inline on the daemon WS read loop, so a stalled
// publish must be bounded by pubCtx rather than blocking the loop forever.
func TestPublishTimeout_StalledBusDoesNotHangReadLoop(t *testing.T) {
	f := New(Deps{QueuePublisher: &pubrec.Publisher{},
		Sender:         newSender(nil),
		Publisher:      blockingPublisher{},
		Logger:         slog.New(slog.DiscardHandler),
		PublishTimeout: 50 * time.Millisecond,
	})

	done := make(chan struct{})
	go func() {
		_ = f.OnInbound(wsserver.InboundFrame{
			OrgID: "org-1",
			Type:  daemon.TypeExecutionUpdate,
			Data:  []byte(`{"seq":1,"executionId":"exe-1","status":"running"}`),
		})
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("handler hung on a stalled publisher, pubCtx timeout is not bounding the publish")
	}
}
