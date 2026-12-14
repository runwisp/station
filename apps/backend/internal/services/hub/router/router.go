// Package router runs the queue consumers that turn dispatch-queue messages
// into execution:dispatch and execution:stop commands over the station's
// daemon connections, and publishes what each daemon answers. Two consumers
// run in parallel:
//
//   - hub-dispatch filters cmd.execution.dispatch
//   - hub-stop     filters cmd.execution.stop
//
// Both ack-and-drop on malformed payloads. A runner can have several daemons
// connected, so a command that names a connection (ConnectionID) goes to
// exactly that one, and only while it is a live connection of the runner:
// a command for one daemon must never reach another, which would answer
// not_found and fail the execution. A dispatch naming a closed or
// foreign connection is acked and dropped; the scheduler's ack-timeout sweep
// re-targets it at a live connection. A command that names none goes to the
// runner's newest connection. When the runner isn't connected, an unnamed
// dispatch and every stop NAK so the queue redelivers (the runner may be
// mid-reconnect, and a daemon keeps its runs across one); so does a stop
// whose install (fingerprint) has no live connection. A stop whose daemon
// never comes back is ended by the stop deadline. Both also NAK when the
// connection's send buffer is full.
//
// A dispatch's result is the daemon's acceptance: ok publishes the DaemonAck
// update; a refusal publishes a diagnostic, fatal (the execution ends
// err/rejected) unless the daemon says a retry may pass, in which case the
// scheduler's ack-deadline sweep dispatches it again. No result (timeout,
// closed connection) is left to that sweep too.
package router

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/sync/errgroup"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/metrics"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/platform/wire"
	"github.com/runwisp/station-backend/internal/protocol/daemon"
	"github.com/runwisp/station-backend/internal/services/hub/wsserver"
)

// Router is the dispatch + stop consumer pair.
type Router struct {
	consumers core.QueueConsumerFactory
	sender    wsserver.Sender
	publisher core.EventPublisher
	ackWait   time.Duration
	// stopRetryBase is the first wait before a refused stop is retried.
	stopRetryBase time.Duration
	clock         timex.Clock
	logger        *slog.Logger
	metrics       *metrics.Registry
}

// New builds a Router. consumers is the queue-consumer factory backing the
// dispatch work queue; publisher carries the daemons' answers (ack updates
// and diagnostics). ackWait is the consumers' AckWait, which is also the
// delay between redeliveries of a failed command.
func New(consumers core.QueueConsumerFactory, sender wsserver.Sender, publisher core.EventPublisher, ackWait time.Duration, logger *slog.Logger, mx *metrics.Registry) *Router {
	if logger == nil {
		logger = slog.Default()
	}
	return &Router{consumers: consumers, sender: sender, publisher: publisher, ackWait: ackWait, stopRetryBase: time.Second, clock: timex.System(), logger: logger, metrics: mx}
}

// Run blocks until ctx is cancelled. It maintains the queue consumers
// hub-dispatch and hub-stop.
func (r *Router) Run(ctx context.Context) error {
	queues := []struct {
		name, topic string
		handle      func([]byte) error
	}{
		{msg.ConsumerHubDispatch, msg.TopicExecutionDispatch, r.dispatchBytes},
		{msg.ConsumerHubStop, msg.TopicExecutionStop, r.stopBytes},
	}
	consumers := make([]core.QueueConsumer, len(queues))
	for i, q := range queues {
		c, err := r.consumers.NewQueueConsumer(ctx, core.QueueConsumerConfig{
			Consumer: q.name, FilterTopic: q.topic, Batch: 8, MaxDeliver: 5, AckWait: r.ackWait,
		})
		if err != nil {
			return fmt.Errorf("router: create %s consumer: %w", q.name, err)
		}
		r.logger.Info("router: consumer ready", "name", q.name, "topic", q.topic)
		consumers[i] = c
	}
	g, gctx := errgroup.WithContext(ctx)
	for i, q := range queues {
		g.Go(func() error {
			err := consumers[i].Run(gctx, func(_ context.Context, m core.InboundMessage) error { return q.handle(m.Data) })
			if errors.Is(err, context.Canceled) {
				return nil
			}
			return err
		})
	}
	return g.Wait()
}

// dispatchBytes handles one hub-dispatch message. Returns
// nil to ack, non-nil to NAK.
func (r *Router) dispatchBytes(data []byte) error {
	var cmd msg.ExecutionDispatchCmd
	if err := wire.Decode(data, &cmd); err != nil {
		r.logger.Warn("router: malformed dispatch", "err", err)
		return nil
	}

	conns := r.sender.RunnerConns(cmd.OrgID, cmd.RunnerID)
	connID := cmd.ConnectionID
	if connID == "" {
		if len(conns) == 0 {
			// NAK so the queue redelivers: the runner may be reconnecting.
			if r.metrics != nil {
				r.metrics.HubDispatchSendFailures.WithLabelValues(metrics.DispatchFailNoConnection).Inc()
			}
			r.logger.Info("router: dispatch deferred (runner not connected)",
				"orgId", cmd.OrgID,
				"runnerId", cmd.RunnerID,
				"executionId", cmd.ExecutionID)
			return fmt.Errorf("router: runner %s/%s not connected", cmd.OrgID, cmd.RunnerID)
		}
		connID = conns[0]
	} else if !slices.Contains(conns, connID) {
		// The connection the scheduler picked closed (or was never this
		// runner's). Another daemon of the runner must not get it, since the
		// row names this connection, so drop it: the ack-timeout sweep
		// re-targets the dispatch at a live connection.
		if r.metrics != nil {
			r.metrics.HubDispatchSendFailures.WithLabelValues(metrics.DispatchFailNoConnection).Inc()
		}
		r.logger.Info("router: dispatch dropped (connection gone)",
			"orgId", cmd.OrgID,
			"runnerId", cmd.RunnerID,
			"connId", connID,
			"executionId", cmd.ExecutionID)
		return nil
	}

	if len(cmd.SecretsUnreadable) > 0 {
		// Sealed under another auth secret key: running without them would
		// run with the wrong environment, and a redelivery can't fix it.
		r.diagnose(cmd.OrgID, cmd.RunnerID, connID, cmd.ExecutionID, codeSecretsUnreadable,
			"the station can't decrypt secret "+strings.Join(cmd.SecretsUnreadable, ", ")+
				" (its auth secret key changed since it was saved): set it again", true)
		return nil
	}
	c := wsserver.Command{
		Type:     daemon.TypeExecutionDispatch,
		Data:     buildDispatch(cmd),
		OnResult: func(_ json.RawMessage, err error) { r.dispatchResult(cmd, connID, err) },
		Requires: daemon.SecretsFeatures(cmd.Script, cmd.Env, cmd.Secrets),
	}
	if _, err := r.sender.Command(connID, c); err != nil {
		var fe *wsserver.FeatureError
		if errors.As(err, &fe) {
			// This daemon can't run the task at all: a redelivery would be
			// refused the same way.
			r.diagnose(cmd.OrgID, cmd.RunnerID, connID, cmd.ExecutionID, string(fe.Code),
				"the runner can't run it: "+fe.Feature+": "+fe.Reason, true)
			return nil
		}
		if r.metrics != nil {
			r.metrics.HubDispatchSendFailures.WithLabelValues(metrics.NormalizeDispatchFailReason(sendFailReason(err))).Inc()
		}
		r.logger.Warn("router: dispatch send failed",
			"orgId", cmd.OrgID,
			"runnerId", cmd.RunnerID,
			"connId", connID,
			"executionId", cmd.ExecutionID,
			"err", err)
		return err
	}
	r.logger.Info("router: dispatch sent",
		"orgId", cmd.OrgID,
		"runnerId", cmd.RunnerID,
		"connId", connID,
		"executionId", cmd.ExecutionID)
	return nil
}

// dispatchResult publishes the daemon's answer to a dispatch.
func (r *Router) dispatchResult(cmd msg.ExecutionDispatchCmd, connID string, err error) {
	var refusal *daemon.ErrorInfo
	switch {
	case err == nil:
		r.publish(msg.TopicExecutionUpdate(cmd.OrgID, cmd.ExecutionID), msg.ExecutionUpdateEvent{
			OrgID: cmd.OrgID, ExecutionID: cmd.ExecutionID, RunnerID: cmd.RunnerID, DaemonAck: true,
		})
	case errors.As(err, &refusal):
		retry := refusal.Retryable || refusal.Code == daemon.ErrorCodeBusy
		r.diagnose(cmd.OrgID, cmd.RunnerID, connID, cmd.ExecutionID, string(refusal.Code), refusal.Message, !retry)
	default:
		r.logger.Info("router: no answer to a dispatch, the ack deadline retries it",
			"orgId", cmd.OrgID, "connId", connID, "executionId", cmd.ExecutionID, "err", err)
	}
}

// stopResult publishes a daemon's refusal of a stop. not_found from the
// install that ran it is final (it has no such run, so it is gone); anything
// else, or a guessed connection's not_found, is only recorded and the stop
// deadline reconciles the row. A refusal a retry may pass (a stop racing its
// dispatch) is sent again until the deadline: given up on, the run would
// keep going with its slot freed.
func (r *Router) stopResult(cmd msg.ExecutionStopCmd, connID string, owner bool, err error) {
	refusal, ok := errors.AsType[*daemon.ErrorInfo](err)
	if !ok {
		return
	}
	r.diagnose(cmd.OrgID, cmd.RunnerID, connID, cmd.ExecutionID, string(refusal.Code), refusal.Message,
		owner && refusal.Code == daemon.ErrorCodeNotFound)
	if refusal.Retryable || refusal.Code == daemon.ErrorCodeBusy {
		r.retryStop(cmd)
	}
}

// retryStop puts cmd back on the stop queue after a backoff (doubling from
// stopRetryBase, at most maxStopRetryDelay), unless that lands past its
// deadline.
func (r *Router) retryStop(cmd msg.ExecutionStopCmd) {
	delay := min(r.stopRetryBase<<min(cmd.Attempt, 10), maxStopRetryDelay)
	if cmd.Deadline.IsZero() || r.clock.Now().Add(delay).After(cmd.Deadline) {
		return
	}
	cmd.Attempt++
	due := r.clock.After(delay)
	go func() {
		<-due
		r.publish(msg.TopicExecutionStop, cmd)
	}()
}

// maxStopRetryDelay caps the wait between a stop's retries.
const maxStopRetryDelay = 8 * time.Second

// maxDiagnosticBytes caps a daemon's refusal code and message: they land in
// a log line and an execution_events row, again on every retry, and a frame
// may carry megabytes.
const maxDiagnosticBytes = 1 << 10

func (r *Router) diagnose(orgID, runnerID, connID, executionID, code, message string, fatal bool) {
	code, message = clip(code, 64), clip(message, maxDiagnosticBytes)
	r.logger.Info("router: daemon refused a command", "orgId", orgID, "runnerId", runnerID, "connId", connID,
		"executionId", executionID, "code", code, "message", message, "fatal", fatal)
	r.publish(msg.TopicExecutionDiagnostic(orgID, executionID), msg.ExecutionDiagnosticEvent{
		OrgID:        orgID,
		ExecutionID:  executionID,
		RunnerID:     runnerID,
		ConnectionID: connID,
		Code:         code,
		Message:      message,
		Fatal:        fatal,
		At:           r.clock.Now().UTC(),
	})
}

func (r *Router) publish(topic string, ev any) {
	ctx, cancel := context.WithTimeout(context.Background(), publishTimeout)
	defer cancel()
	if err := r.publisher.Publish(ctx, topic, ev); err != nil {
		r.logger.Warn("router: publish", "topic", topic, "err", err)
	}
}

// publishTimeout bounds a publish from a command's result, which runs on the
// daemon's read loop.
const publishTimeout = 5 * time.Second

// sendFailReason maps a wsserver.Send error to a bounded metric reason.
func sendFailReason(err error) string {
	switch {
	case errors.Is(err, wsserver.ErrSendBufferFull):
		return metrics.DispatchFailBufferFull
	case errors.Is(err, wsserver.ErrUnknownConnection):
		// Connection vanished between lookup and send.
		return metrics.DispatchFailNoConnection
	default:
		return metrics.DispatchFailSendError
	}
}

// stopBytes handles one hub-stop message. It NAKs (returns
// an error) while the runner has no connection or its send buffer is full;
// everything else is acked: see package doc.
func (r *Router) stopBytes(data []byte) error {
	var cmd msg.ExecutionStopCmd
	if err := wire.Decode(data, &cmd); err != nil {
		r.logger.Warn("router: malformed stop", "err", err)
		return nil
	}

	conns := r.sender.RunnerConns(cmd.OrgID, cmd.RunnerID)
	if len(conns) == 0 {
		// NAK so the queue redelivers: the daemon keeps its runs across a
		// reconnect, and dropping the stop now would leave the run going. If
		// it never comes back, the stop deadline ends the row.
		r.logger.Info("router: stop deferred (runner not connected)",
			"orgId", cmd.OrgID, "runnerId", cmd.RunnerID, "executionId", cmd.ExecutionID)
		return fmt.Errorf("router: runner %s/%s not connected", cmd.OrgID, cmd.RunnerID)
	}
	connID, owner := r.stopTarget(cmd, conns)
	if connID == "" && cmd.Fingerprint != "" {
		// The install that ran it may be reconnecting; another install would
		// only answer not_found.
		r.logger.Info("router: stop deferred (install not connected)",
			"orgId", cmd.OrgID, "runnerId", cmd.RunnerID, "executionId", cmd.ExecutionID)
		return fmt.Errorf("router: install of %s/%s not connected", cmd.OrgID, cmd.RunnerID)
	}
	if connID == "" {
		r.logger.Info("router: stop drop (connection gone)",
			"orgId", cmd.OrgID, "runnerId", cmd.RunnerID, "connId", cmd.ConnectionID,
			"executionId", cmd.ExecutionID)
		return nil
	}

	if _, err := r.sender.Command(connID, wsserver.Command{
		Type:     daemon.TypeExecutionStop,
		Data:     daemon.ExecutionStop{ExecutionID: cmd.ExecutionID},
		OnResult: func(_ json.RawMessage, err error) { r.stopResult(cmd, connID, owner, err) },
	}); err != nil {
		r.logger.Warn("router: stop send failed",
			"connId", connID, "executionId", cmd.ExecutionID, "err", err)
		// A full send buffer is transient: NAK so the queue redelivers. The
		// stop is sent once, and acking it here would leave the run going
		// while the stop deadline frees its slot.
		if errors.Is(err, wsserver.ErrSendBufferFull) {
			return err
		}
	}
	return nil
}

// stopTarget picks the connection a stop goes to among the runner's live
// connections (newest first), and whether it is the install that ran the
// execution (owner), whose not_found is final. That is the connection the
// command names, else the newest one of its install (a daemon keeps its runs
// across a reconnect), else none while that install is away. With no install
// known it guesses: the newest connection when none is named, or the
// runner's only one; with several, a guess could reach a daemon that never had
// the execution, so it gives up ("") and the stop deadline reconciles the row.
func (r *Router) stopTarget(cmd msg.ExecutionStopCmd, conns []string) (connID string, owner bool) {
	switch {
	case cmd.ConnectionID != "" && slices.Contains(conns, cmd.ConnectionID):
		return cmd.ConnectionID, true
	case cmd.Fingerprint != "":
		return r.sender.FingerprintConn(cmd.OrgID, cmd.RunnerID, cmd.Fingerprint)
	case cmd.ConnectionID == "" && len(conns) > 0, len(conns) == 1:
		return conns[0], false
	default:
		return "", false
	}
}

// buildDispatch maps an ExecutionDispatchCmd to execution:dispatch. Script
// is the task's script as stored, sent as its wire spec. Timeout is sent when
// set: absent keeps a runwisp.toml task's own (else none), 0 is none even
// over the TOML's, so an override to none holds. TriggeredBy is station bookkeeping the daemon doesn't need. No notAfter: a dispatch has no
// natural deadline past the ack-deadline sweep, which re-dispatches what was
// never accepted.
func buildDispatch(cmd msg.ExecutionDispatchCmd) daemon.ExecutionDispatch {
	inputs := cmd.InputValues
	if inputs == nil {
		inputs = map[string]string{}
	}
	return daemon.ExecutionDispatch{
		ExecutionID: cmd.ExecutionID,
		TaskID:      cmd.TaskID,
		Spec:        daemon.WireSpec(cmd.Script),
		Inputs:      inputs,
		Params:      wireParams(cmd.Params),
		TimeoutMs:   nonNegative(cmd.Timeout),
		Options:     buildOptions(cmd),
		LogUpload:   logUpload(cmd.LogStorage),
	}
}

// logUpload is what the daemon uploads of a run's log kept in storage s.
func logUpload(s domain.LogStorage) daemon.LogUpload {
	switch s {
	case domain.LogStorageStream:
		return daemon.LogUploadStream
	case domain.LogStorageRunner:
		return daemon.LogUploadNone
	default:
		return daemon.LogUploadArchive
	}
}

// codeSecretsUnreadable is the refusal code of a run whose secrets the
// station can't decrypt.
const codeSecretsUnreadable = "secrets_unreadable"

// buildOptions assembles the optional per-run knobs, nil when none is set.
func buildOptions(cmd msg.ExecutionDispatchCmd) *daemon.RunOptions {
	o := &daemon.RunOptions{Env: cmd.Env, Secrets: cmd.Secrets, Failures: cmd.Failures}
	if cmd.GracefulStop != nil && *cmd.GracefulStop >= 0 {
		o.GracefulStopMs = cmd.GracefulStop
	}
	if cmd.LogMaxSize != nil && *cmd.LogMaxSize > 0 {
		o.LogMaxBytes = *cmd.LogMaxSize
	}
	if onFull := daemon.LogOnFull(cmd.LogOnFull); slices.Contains(daemon.LogOnFullValues, onFull) {
		o.LogOnFull = onFull
	}
	// Failures nil is the default policy, [] means nothing fails: only nil is unset.
	if o.Env == nil && o.Secrets == nil && o.Failures == nil && o.GracefulStopMs == nil && o.LogMaxBytes == 0 && o.LogOnFull == "" {
		return nil
	}
	return o
}

// clip cuts s to at most n bytes without splitting a UTF-8 sequence.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// nonNegative is v with a negative value clamped to 0, nil staying nil.
func nonNegative(v *int) *int {
	if v == nil {
		return nil
	}
	return new(max(*v, 0))
}
