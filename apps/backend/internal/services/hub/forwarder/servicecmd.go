package forwarder

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/ptr"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/wire"
	"github.com/runwisp/station-backend/internal/protocol/daemon"
	"github.com/runwisp/station-backend/internal/services/hub/wsserver"
)

// SubscribeServiceCommands starts the cmd.service.* queue consumers (apply
// and control, sent to every daemon of the runner, refusals logged) and the
// req.service.control responder (control with each daemon's result). An
// offline runner is a no-op; services are re-applied on reconnect by the
// API's reconcile-on-connect path. The commands are queued, so a fleet
// reconnecting at once drops none; one runner's share a topic and go out in
// order (the lane leases one per topic), serviceConsumers runners' at once.
func (f *Forwarder) SubscribeServiceCommands(ctx context.Context, consumers core.QueueConsumerFactory, replier core.Replier) error {
	for range serviceConsumers {
		q, err := consumers.NewQueueConsumer(ctx, core.QueueConsumerConfig{
			Consumer: msg.ConsumerHubService, FilterTopic: msg.TopicFilterCmdServiceAll, Batch: 1, MaxDeliver: 1,
		})
		if err != nil {
			return fmt.Errorf("forwarder: consume service commands: %w", err)
		}
		go func() {
			if err := q.Run(ctx, func(_ context.Context, m core.InboundMessage) error { f.handleServiceCmd(m); return nil }); err != nil && ctx.Err() == nil {
				f.logger.Error("forwarder: service command consumer exited", "err", err)
			}
		}()
	}
	if err := replier.SubscribeReply(ctx, msg.TopicReqServiceControl, "hub", func(m core.InboundMessage) ([]byte, error) {
		var cmd msg.ServiceControlCmd
		if err := wire.Decode(m.Data, &cmd); err != nil {
			return nil, err
		}
		reply := msg.DaemonResultsReply{Results: []msg.DaemonResult{}}
		if c, ok := f.serviceControl(cmd); ok {
			reply = f.fanOut(cmd.OrgID, cmd.RunnerID, cmd.ConnectionID, c)
		}
		return wire.Encode(reply)
	}); err != nil {
		return fmt.Errorf("forwarder: subscribe service.control requests: %w", err)
	}
	return nil
}

// serviceConsumers is how many runners' service commands are sent at once:
// one waiting out a full send buffer holds its consumer.
const serviceConsumers = 8

// handleServiceCmd sends one queued service command.
func (f *Forwarder) handleServiceCmd(m core.InboundMessage) {
	var cmd msg.ServiceCmd
	if err := wire.Decode(m.Data, &cmd); err != nil {
		f.logger.Warn("forwarder: bad service command", "topic", m.Topic, "err", err)
		return
	}
	switch {
	case cmd.Apply != nil:
		f.handleServiceApply(*cmd.Apply)
	case cmd.Control != nil:
		if c, ok := f.serviceControl(*cmd.Control); ok {
			f.sendToConns(cmd.Control.OrgID, cmd.Control.RunnerID, cmd.Control.ConnectionID, c)
		}
	}
}

// handleServiceApply sends service:apply to the runner's daemons, or only
// to cmd.ConnectionID when set.
func (f *Forwarder) handleServiceApply(cmd msg.ServiceApplyCmd) {
	if cmd.RunnerID == "" || !cmd.Service.Valid() {
		return
	}
	if len(cmd.SecretsUnreadable) > 0 {
		// The daemon keeps its last declaration rather than run the service
		// with its secrets missing.
		f.logger.Warn("forwarder: service not applied, its secrets can't be decrypted (auth secret key changed); set them again",
			"orgId", cmd.OrgID, "runnerId", cmd.RunnerID, "service", cmd.Service, "secrets", cmd.SecretsUnreadable)
		return
	}
	f.sendToConns(cmd.OrgID, cmd.RunnerID, cmd.ConnectionID, serviceApply(cmd))
}

// serviceControl builds the command for a ServiceControlCmd: "remove" (the
// service was deleted) is service:remove, the rest service:control.
func (f *Forwarder) serviceControl(cmd msg.ServiceControlCmd) (wsserver.Command, bool) {
	svc := cmd.Service
	if cmd.RunnerID == "" || !svc.Valid() {
		return wsserver.Command{}, false
	}
	if cmd.Action == serviceActionRemove {
		return wsserver.Command{Type: daemon.TypeServiceRemove, Data: daemon.ServiceRemove{TaskID: svc.TaskID, TaskName: svc.TaskName}}, true
	}
	action := daemon.ServiceAction(cmd.Action)
	if !slices.Contains(daemon.ServiceActionValues, action) {
		f.logger.Warn("forwarder: unknown service action", "action", cmd.Action, "service", svc)
		return wsserver.Command{}, false
	}
	return wsserver.Command{Type: daemon.TypeServiceControl, Data: daemon.ServiceControl{TaskID: svc.TaskID, TaskName: svc.TaskName, Action: action}}, true
}

// serviceActionRemove is the ServiceControlCmd action for a deleted service.
const serviceActionRemove = "remove"

// sendToConns sends c to every connection of the runner, or only to only
// (when set and live), logging each daemon's refusal: each daemon of a
// runner runs its own services, while a re-declaration to a daemon that just
// connected goes to that daemon alone.
func (f *Forwarder) sendToConns(orgID, runnerID, only string, c wsserver.Command) {
	for _, connID := range f.sender.RunnerConns(orgID, runnerID) {
		if only != "" && connID != only {
			continue
		}
		c.OnResult = func(_ json.RawMessage, err error) {
			if r := daemonResult(connID, err); !r.OK {
				f.logger.Info("forwarder: daemon refused a command", "type", c.Type, "orgId", orgID,
					"runnerId", runnerID, "connId", connID, "code", r.Code, "message", r.Message)
			}
		}
		if err := f.commandWhenRoom(connID, c); err != nil {
			f.logger.Info("forwarder: command not sent", "type", c.Type, "orgId", orgID,
				"runnerId", runnerID, "connId", connID, "err", err)
		}
	}
}

// commandWhenRoom sends c, waiting out a full send buffer for up to
// sendRetries*sendRetryDelay. A reconnect re-declares every service of the
// daemon at once, past the buffer's 64 frames (queued before welcome, they
// wait for the write loop), and nothing re-sends a dropped one until the
// next reconnect. A connection whose writes stall closes within the write
// timeout, so the wait ends well before the cap. Waiting here, not in a
// goroutine, keeps the commands in order: a retried start must not land
// after a later stop.
func (f *Forwarder) commandWhenRoom(connID string, c wsserver.Command) error {
	for attempt := 0; ; attempt++ {
		_, err := f.sender.Command(connID, c)
		if !errors.Is(err, wsserver.ErrSendBufferFull) || attempt == sendRetries {
			return err
		}
		<-f.clock.After(sendRetryDelay)
	}
}

const (
	sendRetries    = 600
	sendRetryDelay = 50 * time.Millisecond
)

// serviceApply maps the flat ServiceApplyCmd onto service:apply. Every knob
// past Instances is sent only when set, so an omitted one leaves the daemon
// default (a runwisp.toml service's own value). A spec requires its exec feature.
func serviceApply(cmd msg.ServiceApplyCmd) wsserver.Command {
	apply := daemon.ServiceApply{
		TaskID:   cmd.Service.TaskID,
		TaskName: cmd.Service.TaskName,
		Spec:     nullIfEmpty(daemon.WireSpec(cmd.Script)),
		Settings: &daemon.ServiceSettings{
			Instances:           cmd.Instances,
			RestartDelayMs:      cmd.RestartDelay,
			BackoffResetAfterMs: cmd.BackoffResetAfter,
		},
		Options: runOptions(cmd.Env, cmd.Secrets, cmd.GracefulStop, cmd.LogMaxSize, cmd.LogOnFull, cmd.Failures),
		State:   daemon.DesiredStateStopped,
		// Only a stream-mode service uploads its runs' logs (chunks, then the
		// archive); the station refuses any other service run's upload.
		LogUpload: daemon.LogUploadNone,
	}
	if cmd.LogStorage == domain.LogStorageStream {
		apply.LogUpload = daemon.LogUploadStream
	}
	if cmd.Running {
		apply.State = daemon.DesiredStateRunning
	}
	if rb := daemon.Backoff(cmd.RestartBackoff); slices.Contains(daemon.BackoffValues, rb) {
		apply.Settings.RestartBackoff = rb
	}
	// The station spells it on-failure; the wire on_failure.
	if rp := daemon.RestartPolicy(strings.ReplaceAll(cmd.RestartPolicy, "-", "_")); slices.Contains(daemon.RestartPolicyValues, rp) {
		apply.RestartPolicy = rp
	}
	return wsserver.Command{Type: daemon.TypeServiceApply, Data: apply,
		Requires: daemon.SecretsFeatures(apply.Spec, cmd.Env, cmd.Secrets)}
}

// runOptions assembles the per-run knobs, nil when none is set.
func runOptions(env, secrets map[string]string, gracefulStop *int, logMaxSize *int64, logOnFull string, failures []string) *daemon.RunOptions {
	o := &daemon.RunOptions{
		Env:            env,
		Secrets:        secrets,
		GracefulStopMs: gracefulStop,
		LogMaxBytes:    max(ptr.Deref(logMaxSize), 0),
		LogOnFull:      daemon.LogOnFull(logOnFull),
		Failures:       failures,
	}
	// Failures nil is the default policy, [] means nothing fails: only nil is unset.
	if o.Env == nil && o.Secrets == nil && o.GracefulStopMs == nil && o.LogMaxBytes == 0 && o.LogOnFull == "" && o.Failures == nil {
		return nil
	}
	return o
}

func nullIfEmpty(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	return raw
}

// handleServiceAlert publishes events.service.{orgId}.alert for a
// service:status wsserver flagged as a transition into `fatal` or
// `degraded`, or back to `running` after one. Best-effort publish (see
// msg.ServiceAlertEvent).
func (f *Forwarder) handleServiceAlert(frame wsserver.InboundFrame) {
	var st daemon.ServiceStatus
	if err := json.Unmarshal(frame.Data, &st); err != nil {
		f.logger.Warn("forwarder: bad service:status", "connId", frame.ConnectionID, "err", err)
		return
	}
	ev := msg.ServiceAlertEvent{
		OrgID:    frame.OrgID,
		RunnerID: frame.RunnerID,
		Service:  domain.ServiceRef{TaskID: st.TaskID, TaskName: st.TaskName},
		State:    string(st.State),
		At:       f.clock.Now().UnixMilli(),
	}
	// How an instance that is down ended (its exit code or signal): the
	// fatal one, or for a degraded service one that is restarting.
	for _, in := range st.Instances {
		if in.State != daemon.ServiceInstanceStateRunning && (in.LastExitCode != nil || in.LastSignal != "") {
			ev.LastExitCode, ev.LastSignal = in.LastExitCode, wsserver.Signal(in.LastSignal)
			break
		}
	}
	ctx, cancel := f.pubCtx()
	defer cancel()
	if err := f.publisher.Publish(ctx, msg.TopicServiceAlert(frame.OrgID), ev); err != nil {
		f.logger.Warn("forwarder: publish service alert", "orgId", frame.OrgID, "service", ev.Service, "err", err)
	}
}
