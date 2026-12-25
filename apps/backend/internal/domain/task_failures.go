package domain

import "strings"

// defaultFailureReasons mirrors the daemon's model.DefaultFailureTokens: the
// end reasons that count as a failure when a task's `failures` list is unset.
var defaultFailureReasons = []string{
	"failed", "timeout", "crashed", "log_overflow", "start_failed", "unhealthy", "container_down",
	"agent_failed", "missed", "needs_input", "out_of_memory",
}

// FailsOn reports whether the task's `failures` list counts a run that ended
// for the given daemon end reason (e.g. "timeout") as a failure. It resolves
// only the reason tokens the way the daemon does: no list (nil) = the
// built-in default, a bare list replaces it (an empty one: nothing fails), a
// +/- list adjusts it. Exit-code and
// output: tokens only refine `failed` runs, which the Station cannot evaluate,
// so they are skipped.
//
// Note: a runner-synced task has no Station-side list (its runwisp.toml
// classifies it), so it resolves to the default here; fetch the runner's list
// if that ever matters.
func (t Task) FailsOn(reason string) bool {
	set := map[string]bool{}
	delta := false
	if len(t.Failures) > 0 {
		first := strings.TrimSpace(t.Failures[0])
		delta = first != "" && (first[0] == '+' || first[0] == '-')
	}
	if t.Failures == nil || delta {
		for _, r := range defaultFailureReasons {
			set[r] = true
		}
	}
	for _, raw := range t.Failures {
		tok := strings.TrimSpace(raw)
		add := !strings.HasPrefix(tok, "-")
		tok = strings.TrimSpace(strings.TrimLeft(tok, "+-"))
		if tok == "" || strings.HasPrefix(tok, "output:") || (tok[0] >= '0' && tok[0] <= '9') {
			continue
		}
		set[tok] = add
	}
	return set[reason]
}
