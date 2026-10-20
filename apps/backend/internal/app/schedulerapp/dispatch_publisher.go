package schedulerapp

import (
	"context"
	"fmt"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/msg"
)

// queueDispatchPublisher fulfils dispatch.DispatchPublisher by publishing the
// cmd onto cmd.execution.dispatch via the queued publisher port.
// The dispatch work queue is the only safe transport for dispatch: a
// best-effort publish could silently drop it.
type queueDispatchPublisher struct {
	pub core.QueuePublisher
}

func (p queueDispatchPublisher) PublishDispatchCmd(ctx context.Context, cmd msg.ExecutionDispatchCmd) error {
	if err := p.pub.Publish(ctx, msg.TopicExecutionDispatch, cmd); err != nil {
		return fmt.Errorf("scheduler dispatch publisher: js publish: %w", err)
	}
	return nil
}
