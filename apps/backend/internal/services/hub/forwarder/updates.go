package forwarder

import (
	"encoding/json"

	"github.com/runwisp/station-backend/internal/platform/ptr"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/logobject"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/protocol/daemon"
	"github.com/runwisp/station-backend/internal/services/hub/wsserver"
)

// updatesPerSecond is how many execution updates one org's daemons may
// put on the best-effort path per second; see handleExecutionUpdate.
const updatesPerSecond = 500

// handleExecutionUpdate turns one execution:update into an
// ExecutionUpdateEvent. wsserver.ErrAwaitApply means it was queued for the
// state writer and is acked once applied; nil means it may be acked now,
// including one that can never apply (malformed, or for a status this build
// can't read), since a resend would fail the same way; any other error is a
// failed hand-off.
func (f *Forwarder) handleExecutionUpdate(frame wsserver.InboundFrame) error {
	var up daemon.ExecutionUpdate
	if err := json.Unmarshal(frame.Data, &up); err != nil || !domain.ValidExecutionID(up.ExecutionID) || up.Seq <= 0 {
		// Every real update has a seq: one without would only load the
		// state writer every org shares.
		f.logger.Warn("forwarder: unusable execution:update, acking it anyway", "connId", frame.ConnectionID, "seq", up.Seq, "err", err)
		return nil
	}
	ev := msg.ExecutionUpdateEvent{
		OrgID:       frame.OrgID,
		ExecutionID: up.ExecutionID,
		RunnerID:    frame.RunnerID,
		ExitCode:    up.ExitCode,
		StartedAt:   daemon.TimeFromMs(up.StartedAt),
		FinishedAt:  daemon.TimeFromMs(up.FinishedAt),
	}
	if up.TaskID != "" {
		ev.Service = &msg.ServiceRun{
			TaskKey:      up.TaskID,
			Instance:     max(ptr.Deref(up.Instance), 0),
			ConnectionID: frame.ConnectionID,
			Fingerprint:  frame.Fingerprint,
		}
	}
	// A dispatch's ok result is its acceptance (router), so an update is only
	// ever running or finished.
	switch up.Status {
	case daemon.ExecutionStatusRunning:
		ev.Status = string(domain.ExecutionStatusRunning)
	case daemon.ExecutionStatusFinished:
		ev.Status = string(finishedStatus(up.Reason, up.IsFailure))
		ev.TerminalReport = domain.TerminalReport{IsFailure: up.IsFailure}
		if r, ok := reasonEndReason[up.Reason]; ok {
			ev.EndReason = string(r)
		}
		if up.Usage != nil {
			ev.PeakMemoryBytes, ev.CPUTimeMs = up.Usage.PeakMemoryBytes, up.Usage.CpuTimeMs
		}
		f.applyLog(frame, up, &ev)
	default:
		f.logger.Warn("forwarder: unknown execution status, acking it anyway",
			"connId", frame.ConnectionID, "executionId", up.ExecutionID, "status", up.Status)
		return nil
	}

	if up.Status == daemon.ExecutionStatusFinished {
		f.dropOwner(frame.OrgID, frame.RunnerID, up.ExecutionID)
	} else {
		f.noteOwner(frame.OrgID, frame.RunnerID, frame.ConnectionID, up.ExecutionID)
	}

	// Best-effort publish: the fast path statewriter and live viewers converge
	// off. Every org's updates share the state writer's one mailbox, each
	// costing it a database round trip, so an org past its budget skips this
	// path rather than starving the others: its updates still arrive by the
	// queue below.
	if f.spend(&f.updates, frame.OrgID, 1, updatesPerSecond) {
		ctx, cancel := f.pubCtx()
		err := f.publisher.Publish(ctx, msg.TopicExecutionUpdate(frame.OrgID, up.ExecutionID), ev)
		cancel()
		if err != nil {
			f.logger.Warn("forwarder: publish update", "executionId", up.ExecutionID, "err", err)
		}
	}
	// Updates also ride the dispatch work queue: that publish is what the ack
	// waits for, so a dropped best-effort event (a full subscriber mailbox, or
	// past the budget) or a busy scheduler never loses one.
	ev.ConnectionID, ev.Seq = frame.ConnectionID, up.Seq
	qctx, qcancel := f.pubCtx()
	defer qcancel()
	if err := f.reportQueue.Publish(qctx, msg.TopicExecutionReport(frame.OrgID), ev); err != nil {
		return err
	}
	return wsserver.ErrAwaitApply
}

