package forwarder

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/runwisp/station-backend/internal/platform/ptr"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/wire"
	"github.com/runwisp/station-backend/internal/protocol/daemon"
	"github.com/runwisp/station-backend/internal/services/hub/wsserver"
)

// SubscribeServiceCommands wires the cmd.service.* subscribers (apply and
// control, sent to every daemon of the runner, refusals logged) and the
// req.service.control responder (control with each daemon's result). An
// offline runner is a no-op; services are re-applied on reconnect by the
// API's reconcile-on-connect path, so a dropped apply heals itself.
func (f *Forwarder) SubscribeServiceCommands(ctx context.Context, replier core.Replier) error {
	if err := subscribeCmd(ctx, f, msg.TopicFilterCmdServiceApply, "service.apply", f.handleServiceApply); err != nil {
		return err
	}
	if err := subscribeCmd(ctx, f, msg.TopicFilterCmdServiceControl, "service.control", func(cmd msg.ServiceControlCmd) {
		if c, ok := f.serviceControl(cmd); ok {
			f.sendToConns(cmd.OrgID, cmd.RunnerID, cmd.ConnectionID, c)
		}
	}); err != nil {
		return err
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

// handleServiceApply sends service:apply to the runner's daemons, or only
// to cmd.ConnectionID when set.
func (f *Forwarder) handleServiceApply(cmd msg.ServiceApplyCmd) {
	if cmd.RunnerID == "" || cmd.TaskID == "" {
		return
	}
	f.sendToConns(cmd.OrgID, cmd.RunnerID, cmd.ConnectionID, serviceApply(cmd))
}

// serviceControl builds the command for a ServiceControlCmd: "remove" (the
// service was deleted) is service:remove, the rest service:control.
func (f *Forwarder) serviceControl(cmd msg.ServiceControlCmd) (wsserver.Command, bool) {
	if cmd.RunnerID == "" || cmd.TaskID == "" {
		return wsserver.Command{}, false
	}
	if cmd.Action == serviceActionRemove {
		return wsserver.Command{Type: daemon.TypeServiceRemove, Data: daemon.ServiceRemove{TaskID: cmd.TaskID}}, true
	}
	action := daemon.ServiceAction(cmd.Action)
	if !slices.Contains(daemon.ServiceActionValues, action) {
		f.logger.Warn("forwarder: unknown service action", "action", cmd.Action, "taskId", cmd.TaskID)
		return wsserver.Command{}, false
	}
	return wsserver.Command{Type: daemon.TypeServiceControl, Data: daemon.ServiceControl{TaskID: cmd.TaskID, Action: action}}, true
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
// daemon at once, past the buffer's 64 frames, and nothing re-sends a dropped
// one until the next reconnect. Waiting here, not in a goroutine, keeps the
// commands in order: a retried start must not land after a later stop.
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
	sendRetries    = 40
	sendRetryDelay = 50 * time.Millisecond
)

