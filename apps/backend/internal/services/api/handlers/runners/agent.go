package runnershandlers

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/wire"
)

func registerRestart(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "runners-restart",
		Method:      http.MethodPost,
		Path:        "/api/v1/orgs/{orgId}/runners/{runnerId}/restart",
		Summary:     "Restart a runner's daemons",
		Description: "Sends agent:restart to every connected daemon of the runner and returns each one's answer. delivered=false with no results means the runner was offline.",
		Tags:        []string{"runners"},
		Metadata: map[string]any{
			middleware.MetaPermissions: []string{"runners.manage.restart"},
		},
	}, func(ctx context.Context, in *RunnerPathInput) (*AgentCommandOutput, error) {
		out, err := deps.agentCommand(ctx, msg.RunnerAgentRequest{OrgID: in.OrgID, RunnerID: in.RunnerID, Action: msg.RunnerAgentRestart})
		if err == nil {
			deps.Service.RecordRestart(ctx, in.OrgID, in.RunnerID, out.Body.Delivered)
		}
		return out, err
	})
}

func registerUpgrade(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "runners-upgrade",
		Method:      http.MethodPost,
		Path:        "/api/v1/orgs/{orgId}/runners/{runnerId}/upgrade",
		Summary:     "Upgrade a runner's daemons",
		Description: "Sends agent:upgrade to every connected daemon of the runner, asking it to install the given version and restart into it, and returns each one's answer. delivered=false with no results means the runner was offline.",
		Tags:        []string{"runners"},
		Metadata: map[string]any{
			middleware.MetaPermissions: []string{"runners.manage.upgrade"},
		},
	}, func(ctx context.Context, in *UpgradeRunnerInput) (*AgentCommandOutput, error) {
		out, err := deps.agentCommand(ctx, msg.RunnerAgentRequest{
			OrgID: in.OrgID, RunnerID: in.RunnerID, Action: msg.RunnerAgentUpgrade, Version: in.Body.Version,
		})
		if err == nil {
			deps.Service.RecordUpgrade(ctx, in.OrgID, in.RunnerID, in.Body.Version, out.Body.Delivered)
		}
		return out, err
	})
}

// agentCommand asks Hub to send req to the runner's daemons and waits for
// their answers.
func (deps Deps) agentCommand(ctx context.Context, req msg.RunnerAgentRequest) (*AgentCommandOutput, error) {
	// Resolve the runner first so a bad ID is a clean 404.
	if _, err := deps.Service.GetRunner(ctx, req.OrgID, req.RunnerID); err != nil {
		return nil, mapErr(err)
	}
	if deps.Requester == nil {
		return nil, huma.Error503ServiceUnavailable("Runner commands are not available.")
	}
	res, err := AskDaemons(ctx, deps.Requester, msg.TopicReqRunnerAgent, req)
	if err != nil {
		return nil, err
	}
	return &AgentCommandOutput{Body: res}, nil
}

// AskDaemons sends req to Hub on topic, which fans a command out to a
// runner's daemons, and collects their answers.
func AskDaemons(ctx context.Context, r core.Requester, topic string, req any) (DaemonResults, error) {
	out := DaemonResults{Results: []DaemonResultDTO{}}
	data, err := wire.Encode(req)
	if err != nil {
		return out, err
	}
	raw, err := r.Request(ctx, topic, data, msg.DaemonCommandTimeout+5*time.Second)
	var reply msg.DaemonResultsReply
	if err == nil {
		err = wire.Decode(raw, &reply)
	}
	if err != nil {
		return out, huma.Error502BadGateway("Couldn't reach the runner's daemons.", err)
	}
	for _, res := range reply.Results {
		out.Results = append(out.Results, DaemonResultDTO(res))
		if res.OK {
			out.Delivered = true
		} else if out.Reason == "" {
			out.Reason = res.Message
		}
	}
	if out.Delivered {
		out.Reason = ""
	}
	return out, nil
}
