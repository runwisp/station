package dispatchmgmt

import (
	"context"
	"fmt"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/msg"
)

// CmdPublisher publishes ExecutionEnqueueCmd and queued reports onto topics
// belonging to the dispatch work queue. It rides core.QueuePublisher
// (the at-least-once queue-publish port), which owns encoding, so this
// adapter never names a concrete event bus.
type CmdPublisher struct {
	pub core.QueuePublisher
}

// NewCmdPublisher wires the work-queue publisher.
func NewCmdPublisher(pub core.QueuePublisher) *CmdPublisher {
	return &CmdPublisher{pub: pub}
}

// PublishEnqueueCmd publishes onto cmd.execution.enqueue.{orgID}.
func (p *CmdPublisher) PublishEnqueueCmd(ctx context.Context, orgID string, cmd msg.ExecutionEnqueueCmd) error {
	if err := p.pub.Publish(ctx, msg.TopicExecutionEnqueue(orgID), cmd); err != nil {
		return fmt.Errorf("dispatchmgmt publisher: publish enqueue: %w", err)
	}
	return nil
}

// PublishReport publishes onto cmd.execution.report.{orgID}.
func (p *CmdPublisher) PublishReport(ctx context.Context, orgID string, ev msg.ExecutionUpdateEvent) error {
	if err := p.pub.Publish(ctx, msg.TopicExecutionReport(orgID), ev); err != nil {
		return fmt.Errorf("dispatchmgmt publisher: publish report: %w", err)
	}
	return nil
}
