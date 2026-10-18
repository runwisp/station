package msg

import "testing"

func TestTopicBuilders(t *testing.T) {
	cases := []struct {
		name string
		got  string
		want string
	}{
		{"enqueue", TopicExecutionEnqueue("org-7"), "cmd.execution.enqueue.org-7"},
		{"execution update", TopicExecutionUpdate("org-7", "exec-1"), "events.execution.org-7.exec-1.update"},
		{"execution log response", TopicExecutionLogResponse("req-42"), "events.execution.log.response.req-42"},
		{"log listen", TopicLogListen("o", "r"), "cmd.log.listen.o.r"},
		{"log stop", TopicLogStop("o", "r"), "cmd.log.stop.o.r"},
		{"log request", TopicLogRequest("o", "r"), "cmd.log.request.o.r"},
		{"log grep", TopicLogGrep("o", "r"), "cmd.log.grep.o.r"},
		{"log grep events", TopicLogGrepEvents("req-42"), "events.log.grep.req-42"},
		{"runner disconnect", TopicRunnerDisconnect("o", "r"), "cmd.runner.disconnect.o.r"},
		{"runner connected", TopicRunnerConnected("o", "r"), "events.runner.o.r.connected"},
		{"runner disconnected", TopicRunnerDisconnected("o", "r"), "events.runner.o.r.disconnected"},
		{"runner token used", TopicRunnerTokenUsed("o", "r"), "events.runner.o.r.token_used"},
		{"schedule upsert", TopicScheduleUpsert("o"), "events.schedule.o.upsert"},
		{"schedule delete", TopicScheduleDelete("o"), "events.schedule.o.delete"},
		{"notification inbox", TopicNotificationInbox("o"), "events.notification.o.inbox"},
		{"notification raised", TopicNotificationRaised("o"), "events.notification.o.raised"},
		{"org deleted", TopicOrgDeleted("o"), "events.org.o.deleted"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.got != c.want {
				t.Fatalf("got %q, want %q", c.got, c.want)
			}
		})
	}
}

func TestStaticTopicsAndConstants(t *testing.T) {
	if TopicReqRunnerAuth != "req.runner.auth" {
		t.Fatalf("runner auth topic changed: %q", TopicReqRunnerAuth)
	}
	if TopicFilterCmdExecutionAll != "cmd.execution.>" {
		t.Fatalf("filter changed: %q", TopicFilterCmdExecutionAll)
	}
}
