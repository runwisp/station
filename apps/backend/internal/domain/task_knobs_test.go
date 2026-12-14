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

	if got := full.DaemonKnobs(nil, nil); !reflect.DeepEqual(got, full) {
		t.Errorf("Station task knobs = %+v, want all", got)
	}

	toml := full
	toml.Sync = &sync
	toml.OverriddenFields = []string{OverrideEnv, OverrideFailures}
	got := toml.DaemonKnobs(nil, nil)
	if got.Timeout != nil || got.GracefulStop != nil || got.LogOnFull != "" {
		t.Errorf("TOML task sent unpinned knobs: %+v", got)
	}
	if got.Env["A"] != "1" || !reflect.DeepEqual(got.Failures, []string{"+3"}) {
		t.Errorf("TOML task dropped its overrides: %+v", got)
	}

	toml.OverriddenFields = []string{OverrideScript}
	if got := toml.DaemonKnobs(nil, nil); got.Timeout == nil || got.Env == nil {
		t.Errorf("overridden script must send every knob: %+v", got)
	}
}

// An env overridden to empty is sent as an empty map, which clears the TOML
// task's env; anywhere else an empty env is not sent.
func TestDaemonKnobsEmptyEnv(t *testing.T) {
	sync := "s1"
	toml := Task{Sync: &sync, OverriddenFields: []string{OverrideEnv}}
	if got := toml.DaemonKnobs(nil, nil).Env; got == nil || len(got) != 0 {
		t.Errorf("TOML env overridden to empty = %#v, want an empty map", got)
	}
	toml.OverriddenFields = nil
	toml.Env = map[string]string{}
	if got := toml.DaemonKnobs(nil, nil).Env; got != nil {
		t.Errorf("TOML env not overridden = %#v, want nil", got)
	}
	if got := (Task{Env: map[string]string{}}).DaemonKnobs(nil, nil).Env; got != nil {
		t.Errorf("Station task's empty env = %#v, want nil", got)
	}
}

// A TOML task's timeout goes out only when overridden; overridden to none it
// is an explicit 0, since an absent one keeps the TOML's.
func TestDaemonKnobsTimeout(t *testing.T) {
	sync, minute := "s1", 60000
	toml := Task{Sync: &sync, Timeout: &minute}
	if got := toml.DaemonKnobs(nil, nil).Timeout; got != nil {
		t.Errorf("not overridden: %v, want nil", *got)
	}
	toml.OverriddenFields, toml.Timeout = []string{OverrideTimeout}, nil
	if got := toml.DaemonKnobs(nil, nil).Timeout; got == nil || *got != 0 {
		t.Errorf("overridden to none: %v, want 0", got)
	}
	if got := (Task{}).DaemonKnobs(nil, nil).Timeout; got != nil {
		t.Errorf("Station task without a timeout: %v, want nil", *got)
	}
}

// The runner's variables go under the env wherever Station supplies it; the
// task's own win. A TOML task whose env Station doesn't supply gets none.
func TestDaemonKnobsRunnerEnv(t *testing.T) {
	runner := map[string]string{"DOMAIN": "a.example", "A": "runner"}
	station := Task{Env: map[string]string{"A": "task"}}
	want := map[string]string{"DOMAIN": "a.example", "A": "task"}
	if got := station.DaemonKnobs(runner, nil).Env; !reflect.DeepEqual(got, want) {
		t.Errorf("Station task env = %v, want %v", got, want)
	}
	if station.Env["DOMAIN"] != "" {
		t.Error("the merge wrote into the task's own env")
	}
	if got := (Task{}).DaemonKnobs(runner, nil).Env; !reflect.DeepEqual(got, runner) {
		t.Errorf("Station task without env = %v, want the runner's", got)
	}

	sync := "s1"
	toml := Task{Sync: &sync, Env: map[string]string{"A": "task"}}
	if got := toml.DaemonKnobs(runner, nil).Env; got != nil {
		t.Errorf("TOML task env not overridden = %v, want nil", got)
	}
	toml.OverriddenFields = []string{OverrideEnv}
	if got := toml.DaemonKnobs(runner, nil).Env; !reflect.DeepEqual(got, want) {
		t.Errorf("TOML task env overridden = %v, want %v", got, want)
	}
	toml.OverriddenFields = []string{OverrideScript}
	if got := toml.DaemonKnobs(runner, nil).Env; !reflect.DeepEqual(got, want) {
		t.Errorf("TOML task script overridden = %v, want %v", got, want)
	}
}
