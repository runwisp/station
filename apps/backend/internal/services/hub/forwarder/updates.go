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
	// A service's run names it; the state writer drops one naming it by both.
	if svc := (domain.ServiceRef{TaskID: up.TaskID, TaskName: up.TaskName}); svc != (domain.ServiceRef{}) {
		ev.Service = &msg.ServiceRun{
			Service:      svc,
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
		ev.TerminalReport = domain.TerminalReport{IsFailure: up.IsFailure, Signal: wsserver.Signal(up.Signal)}
		if r, ok := reasonEndReason[up.Reason]; ok {
			ev.EndReason = string(r)
		}
		if up.Usage != nil {
			ev.PeakMemoryBytes, ev.CPUTimeMs, ev.MemoryKiBSeconds = up.Usage.PeakMemoryBytes, up.Usage.CpuTimeMs, up.Usage.MemoryKibSeconds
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
	// Both copies carry the connection: the state writer ignores a running
	// report from the connection it gave up on (zombieCancelIfResurrected).
	ev.ConnectionID = frame.ConnectionID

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
	ev.Seq = up.Seq
	qctx, qcancel := f.pubCtx()
	defer qcancel()
	if err := f.reportQueue.Publish(qctx, msg.TopicExecutionReport(frame.OrgID), ev); err != nil {
		return err
	}
	return wsserver.ErrAwaitApply
}

// applyLog copies the archive coordinates of a finished update onto ev. The
// key is a trust boundary: only a key upload:request issues for this
// execution's archive may be recorded, or a compromised runner could point
// later downloads and retention deletes at another organization's objects.
// A rejected key is dropped with its size and chunk count; the execution
// still finishes.
func (f *Forwarder) applyLog(frame wsserver.InboundFrame, up daemon.ExecutionUpdate, ev *msg.ExecutionUpdateEvent) {
	if up.Log == nil || up.Log.Key == "" {
		return
	}
	if !logobject.ValidArchiveKey(frame.OrgID, up.ExecutionID, up.Log.Key) {
		f.logger.Warn("forwarder: rejecting log key outside the execution's object key",
			"connId", frame.ConnectionID, "orgId", frame.OrgID, "executionId", up.ExecutionID)
		return
	}
	ev.LogPath = up.Log.Key
	ev.LogSize = max(up.Log.Bytes, 0)
	// A negative chunk count would make the statewriter's delete list
	// allocation panic. Only a positive count is meaningful.
	if up.Log.Chunks != nil && *up.Log.Chunks >= 0 {
		ev.LogChunks = up.Log.Chunks
	}
	ev.TerminalReport.LogFirstLine = max(up.Log.FirstLine, 0)
}

// reasonStatus maps the end reasons that mean something other than a pass or
// a fail (a stop, a timeout, a skip) onto their domain status. Pass or fail is
// isFailure's alone (finishedStatus), so succeeded and failed aren't here.
var reasonStatus = map[daemon.EndReason]domain.ExecutionStatus{
	daemon.EndReasonStopped:       domain.ExecutionStatusStopped,
	daemon.EndReasonDaemonStopped: domain.ExecutionStatusStopped,
	daemon.EndReasonTimeout:       domain.ExecutionStatusTimeout,
	daemon.EndReasonSkipped:       domain.ExecutionStatusSkip,
	daemon.EndReasonDstSkipped:    domain.ExecutionStatusSkip,
	daemon.EndReasonQueueFull:     domain.ExecutionStatusSkip,
	daemon.EndReasonMissed:        domain.ExecutionStatusSkip,
}

// reasonEndReason keeps the daemon reasons that explain a run beyond its
// status. A fixed map, not a pass-through: the end reason is a metric label
// (terminalize) and must stay a bounded set. Plain succeeded / failed /
// stopped / timeout say nothing the status doesn't.
var reasonEndReason = map[daemon.EndReason]domain.EndReason{
	daemon.EndReasonStartFailed:   domain.EndReasonStartFailed,
	daemon.EndReasonSkipped:       domain.EndReasonConcurrencyLimit,
	daemon.EndReasonQueueFull:     domain.EndReasonQueueLimit,
	daemon.EndReasonCrashed:       domain.EndReasonCrashed,
	daemon.EndReasonLogOverflow:   domain.EndReasonLogOverflow,
	daemon.EndReasonUnhealthy:     domain.EndReasonUnhealthy,
	daemon.EndReasonContainerDown: domain.EndReasonContainerDown,
	daemon.EndReasonDaemonStopped: domain.EndReasonDaemonStopped,
	daemon.EndReasonAgentFailed:   domain.EndReasonAgentFailed,
	daemon.EndReasonNeedsInput:    domain.EndReasonNeedsInput,
	daemon.EndReasonMissed:        domain.EndReasonMissed,
	daemon.EndReasonOutOfMemory:   domain.EndReasonOutOfMemory,
	daemon.EndReasonDstSkipped:    domain.EndReasonDSTSkipped,
}

// finishedStatus is the domain status of a finished execution. A stop, a
// timeout or a skip has its own status; otherwise the daemon's isFailure alone
// says whether the run failed, whatever the reason: a succeeded exit an
// output rule counts is err, and a failed exit the task's failures rules
// exclude is ok (its exit code still says how it ended). Without isFailure
// (a daemon that didn't say) only a succeeded reason is ok.
func finishedStatus(reason daemon.EndReason, isFailure *bool) domain.ExecutionStatus {
	if st, ok := reasonStatus[reason]; ok {
		return st
	}
	if isFailure != nil {
		if *isFailure {
			return domain.ExecutionStatusErr
		}
		return domain.ExecutionStatusOK
	}
	if reason == daemon.EndReasonSucceeded {
		return domain.ExecutionStatusOK
	}
	return domain.ExecutionStatusErr
}
