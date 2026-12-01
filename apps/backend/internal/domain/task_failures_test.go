package domain

import "testing"

func TestTaskFailsOn(t *testing.T) {
	cases := []struct {
		failures []string
		reason   string
		want     bool
	}{
		{nil, "timeout", true},
		{nil, "stopped", false},
		{[]string{}, "timeout", false}, // empty, not nil: nothing fails
		{[]string{}, "failed", false},
		{[]string{"-timeout"}, "timeout", false},
		{[]string{"-timeout"}, "failed", true},
		{[]string{"+stopped"}, "stopped", true},
		{[]string{"failed", "42"}, "timeout", false},
		{[]string{"failed", "output:err"}, "failed", true},
	}
	for _, c := range cases {
		if got := (Task{Failures: c.failures}).FailsOn(c.reason); got != c.want {
			t.Errorf("failures=%v reason=%s: got %v want %v", c.failures, c.reason, got, c.want)
		}
	}
}
