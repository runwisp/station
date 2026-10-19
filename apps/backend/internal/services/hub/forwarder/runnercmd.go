package forwarder

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/wire"
	"github.com/runwisp/station-backend/internal/protocol/daemon"
	"github.com/runwisp/station-backend/internal/services/hub/wsserver"
)

// SubscribeRunnerCommands answers req.runner.agent: agent:restart or
// agent:upgrade to every daemon of the runner, replying with each daemon's
// result. An offline runner gets an empty result list.
func (f *Forwarder) SubscribeRunnerCommands(ctx context.Context, replier core.Replier) error {
	if err := replier.SubscribeReply(ctx, msg.TopicReqRunnerAgent, "hub", func(m core.InboundMessage) ([]byte, error) {
		var req msg.RunnerAgentRequest
		if err := wire.Decode(m.Data, &req); err != nil {
			return nil, err
		}
		return wire.Encode(f.agentCommand(req))
	}); err != nil {
		return fmt.Errorf("forwarder: subscribe runner.agent: %w", err)
	}
	return nil
}

func (f *Forwarder) agentCommand(req msg.RunnerAgentRequest) msg.DaemonResultsReply {
	var c wsserver.Command
	switch req.Action {
	case msg.RunnerAgentRestart:
		c = wsserver.Command{Type: daemon.TypeAgentRestart, Requires: []string{domain.FeatureAgentRestart}}
	case msg.RunnerAgentUpgrade:
		c = wsserver.Command{Type: daemon.TypeAgentUpgrade, Requires: []string{domain.FeatureAgentUpgrade},
			Data: daemon.AgentUpgrade{Version: req.Version}}
	default:
		f.logger.Warn("forwarder: unknown agent action", "action", req.Action)
		return msg.DaemonResultsReply{Results: []msg.DaemonResult{}}
	}
	return f.fanOut(req.OrgID, req.RunnerID, "", c)
}

// fanOut sends c to every connection of the runner (only that one when only
// is set) and collects each daemon's result. Each daemon of a runner runs its
// own process and services, so a runner-wide command reaches all of them.
func (f *Forwarder) fanOut(orgID, runnerID, only string, c wsserver.Command) msg.DaemonResultsReply {
	// The command's timeout bounds the wait: every sent command gets its
	// OnResult, an answer or ErrCommandTimeout, exactly once.
	c.Timeout = msg.DaemonCommandTimeout
	var (
		mu  sync.Mutex
		wg  sync.WaitGroup
		out = msg.DaemonResultsReply{Results: []msg.DaemonResult{}}
	)
	collect := func(connID string, err error) {
		r := daemonResult(connID, err)
		if !r.OK {
			f.logger.Info("forwarder: daemon refused a command", "type", c.Type, "orgId", orgID,
				"runnerId", runnerID, "connId", connID, "code", r.Code, "message", r.Message)
		}
		mu.Lock()
		out.Results = append(out.Results, r)
		mu.Unlock()
		wg.Done()
	}
	for _, connID := range f.sender.RunnerConns(orgID, runnerID) {
		if only != "" && connID != only {
			continue
		}
		wg.Add(1)
		c.OnResult = func(_ json.RawMessage, err error) { collect(connID, err) }
		if _, err := f.sender.Command(connID, c); err != nil {
			collect(connID, err)
		}
	}
	wg.Wait()
	return out
}

func daemonResult(connID string, err error) msg.DaemonResult {
	r := msg.DaemonResult{ConnectionID: connID}
	var (
		fe      *wsserver.FeatureError
		refusal *daemon.ErrorInfo
	)
	switch {
	case err == nil:
		r.OK = true
	case errors.As(err, &fe):
		r.Code, r.Message = msg.DaemonResultUnsupported, fe.Reason
	case errors.As(err, &refusal):
		r.Code, r.Message = string(refusal.Code), refusal.Message
	default:
		r.Code, r.Message = msg.DaemonResultNoAnswer, err.Error()
	}
	return r
}
