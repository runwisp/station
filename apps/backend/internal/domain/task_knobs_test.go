package domain

import (
	"reflect"
	"testing"
)

// A TOML task sends the daemon only its overridden knobs; a Station task, or a
// TOML task with an overridden script, sends them all.
func TestDaemonKnobs(t *testing.T) {
	sync, timeout, grace := "s1", 10, 5
	full := Task{
		Timeout: &timeout, Env: map[string]string{"A": "1"}, GracefulStop: &grace,
		LogOnFull: "kill", Failures: []string{"+3"},
	}

	if got := full.DaemonKnobs(); !reflect.DeepEqual(got, full) {
		t.Errorf("Station task knobs = %+v, want all", got)
	}

	toml := full
	toml.Sync = &sync
	toml.OverriddenFields = []string{OverrideEnv, OverrideFailures}
	got := toml.DaemonKnobs()
	if got.Timeout != nil || got.GracefulStop != nil || got.LogOnFull != "" {
		t.Errorf("TOML task sent unpinned knobs: %+v", got)
	}
	if got.Env["A"] != "1" || !reflect.DeepEqual(got.Failures, []string{"+3"}) {
		t.Errorf("TOML task dropped its overrides: %+v", got)
	}

	toml.OverriddenFields = []string{OverrideScript}
	if got := toml.DaemonKnobs(); got.Timeout == nil || got.Env == nil {
		t.Errorf("overridden script must send every knob: %+v", got)
	}
}
