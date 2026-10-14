package eventbus

import "testing"

func TestMatch(t *testing.T) {
	cases := []struct {
		topic  string
		filter string
		want   bool
	}{
		{"cmd.execution.enqueue.org1", "cmd.execution.enqueue.>", true},
		{"cmd.execution.enqueue.org1.extra", "cmd.execution.enqueue.>", true},
		{"cmd.execution.enqueue", "cmd.execution.enqueue.>", false}, // `>` needs ≥1 token
		{"cmd.execution.report.org1", "cmd.execution.enqueue.>", false},
		{"events.notification.org1.raised", "events.notification.*.raised", true},
		{"events.notification.org1.inbox", "events.notification.*.raised", false},
		{"events.notification.org1.x.raised", "events.notification.*.raised", false}, // * is one token
		{"cmd.execution.dispatch.hub.hub-1", "cmd.execution.dispatch.hub.hub-1", true},
		{"cmd.execution.dispatch.hub.hub-2", "cmd.execution.dispatch.hub.hub-1", false},
		{"cmd.execution.x", "cmd.execution.>", true},
		{"cmd.execution", "cmd.execution.>", false},
		{"a.b.c", "a.*.c", true},
		{"a.b", "a.*.c", false},
	}
	for _, c := range cases {
		if got := match(tokens(c.topic), tokens(c.filter)); got != c.want {
			t.Errorf("match(%q, %q)=%v want %v", c.topic, c.filter, got, c.want)
		}
	}
}
