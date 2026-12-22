package forwarder

import (
	"encoding/json"
	"testing"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/protocol/daemon"
	"github.com/runwisp/station-backend/internal/services/hub/wsserver"
	"github.com/runwisp/station-backend/internal/testutil/pubrec"
)

// Restart goes to every daemon of the runner that can restart itself; each
// answers for itself.
func TestAgentRestart_ResultPerDaemon(t *testing.T) {
	sender := newSender(map[string][]string{"org-1:rnr-1": {"c-1", "c-2", "c-3"}})
	sender.grant("c-1", domain.FeatureAgentRestart)
	sender.grant("c-2", domain.FeatureAgentRestart)
	sender.answer = func(c sentCommand) (json.RawMessage, error) {
		if c.connID == "c-2" {
			return nil, errResult(daemon.ErrorCodeBusy, "already restarting")
		}
		return okResult(nil), nil
	}
	f := newForwarder(sender, &pubrec.Publisher{})

	reply := f.agentCommand(msg.RunnerAgentRequest{OrgID: "org-1", RunnerID: "rnr-1", Action: msg.RunnerAgentRestart})
	byConn := map[string]msg.DaemonResult{}
	for _, r := range reply.Results {
		byConn[r.ConnectionID] = r
	}
	if len(byConn) != 3 || !byConn["c-1"].OK || byConn["c-2"].Code != "busy" ||
		byConn["c-3"].Code != msg.DaemonResultUnsupported {
		t.Fatalf("results = %+v", reply.Results)
	}
	if cmds := sender.sent(daemon.TypeAgentRestart); len(cmds) != 2 || cmds[0].cmd.Requires[0] != domain.FeatureAgentRestart {
		t.Fatalf("sent = %+v", cmds)
	}
}

func TestAgentUpgrade_SendsVersion(t *testing.T) {
	sender := newSender(map[string][]string{"org-1:rnr-1": {"c-1"}})
	sender.grant("c-1", domain.FeatureAgentUpgrade)
	sender.answer = func(sentCommand) (json.RawMessage, error) { return okResult(nil), nil }
	f := newForwarder(sender, &pubrec.Publisher{})

	reply := f.agentCommand(msg.RunnerAgentRequest{OrgID: "org-1", RunnerID: "rnr-1", Action: msg.RunnerAgentUpgrade, Version: "v1.10.2"})
	cmds := sender.sent(daemon.TypeAgentUpgrade)
	if len(reply.Results) != 1 || !reply.Results[0].OK || cmds[0].cmd.Data.(daemon.AgentUpgrade).Version != "v1.10.2" {
		t.Fatalf("reply %+v, sent %+v", reply, cmds)
	}
}

func TestAgentCommand_OfflineRunner(t *testing.T) {
	f := newForwarder(newSender(map[string][]string{}), &pubrec.Publisher{})
	reply := f.agentCommand(msg.RunnerAgentRequest{OrgID: "org-1", RunnerID: "rnr-1", Action: msg.RunnerAgentRestart})
	if reply.Results == nil || len(reply.Results) != 0 {
		t.Fatalf("reply = %+v", reply)
	}
}

func TestAgentCommand_NoAnswer(t *testing.T) {
	sender := newSender(map[string][]string{"org-1:rnr-1": {"c-1"}})
	sender.grant("c-1", domain.FeatureAgentRestart)
	sender.answer = func(sentCommand) (json.RawMessage, error) { return nil, wsserver.ErrConnectionClosed }
	f := newForwarder(sender, &pubrec.Publisher{})
	reply := f.agentCommand(msg.RunnerAgentRequest{OrgID: "org-1", RunnerID: "rnr-1", Action: msg.RunnerAgentRestart})
	if reply.Results[0].Code != msg.DaemonResultNoAnswer {
		t.Fatalf("reply = %+v", reply)
	}
}
