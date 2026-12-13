package domain

import (
	"reflect"
	"strings"
	"testing"
)

// Untouched names keep their sealed value; nil removes; CopyFrom reads the
// state before the patch, so a rename works in any map order.
func TestApplySecretPatch(t *testing.T) {
	cur := map[string]string{"OLD": "s-old", "KEEP": "s-keep", "GONE": "s-gone"}
	got := ApplySecretPatch(cur, map[string]*SecretChange{
		"NEW":  {CopyFrom: "OLD"},
		"OLD":  nil,
		"GONE": nil,
		"SET":  {Sealed: "s-set"},
	})
	want := map[string]string{"NEW": "s-old", "KEEP": "s-keep", "SET": "s-set"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("patched = %v, want %v", got, want)
	}
	if cur["OLD"] != "s-old" || len(cur) != 3 {
		t.Error("the patch wrote into the current map")
	}

	if got := ApplySecretPatch(cur, map[string]*SecretChange{"X": {CopyFrom: "MISSING"}}); !reflect.DeepEqual(got, cur) {
		t.Errorf("copy from a missing secret changed %v into %v", cur, got)
	}
	if got := ApplySecretPatch(map[string]string{"A": "s"}, map[string]*SecretChange{"A": nil}); got != nil {
		t.Errorf("all removed = %v, want nil", got)
	}
	if got := ApplySecretPatch(nil, nil); got != nil {
		t.Errorf("nothing = %v, want nil", got)
	}
}

func TestCheckVars(t *testing.T) {
	if err := CheckVars(map[string]string{"A": "1"}, map[string]string{"B": "s"}); err != nil {
		t.Errorf("disjoint: %v", err)
	}
	if err := CheckVars(map[string]string{"A": "1"}, map[string]string{"A": "s"}); err == nil {
		t.Error("a name both plain and secret: want an error")
	}
	if err := CheckVars(nil, map[string]string{"A=B": "s"}); err == nil {
		t.Error("a secret name with '=': want an error")
	}
	if err := CheckVars(nil, map[string]string{"BIG": strings.Repeat("x", MaxSecretsBytes)}); err == nil {
		t.Error("secrets past the cap: want an error")
	}
}

// A task-level name, plain or secret, hides the runner's of either kind; the
// two results stay apart.
func TestRunEnv(t *testing.T) {
	env, secrets := RunEnv(
		map[string]string{"DOMAIN": "r", "DB_PASSWORD": "r-plain"},
		map[string]string{"TOKEN": "r-sealed", "REGION": "r-sealed"},
		map[string]string{"REGION": "t-plain"},
		map[string]string{"DB_PASSWORD": "t-sealed"},
	)
	if want := map[string]string{"DOMAIN": "r", "REGION": "t-plain"}; !reflect.DeepEqual(env, want) {
		t.Errorf("env = %v, want %v", env, want)
	}
	if want := map[string]string{"TOKEN": "r-sealed", "DB_PASSWORD": "t-sealed"}; !reflect.DeepEqual(secrets, want) {
		t.Errorf("secrets = %v, want %v", secrets, want)
	}
	if env, secrets := RunEnv(nil, nil, nil, nil); env != nil || secrets != nil {
		t.Errorf("nothing = %v %v, want nil", env, secrets)
	}
}

// Secrets travel with the env: on a TOML task only under the env override.
func TestDaemonKnobsSecrets(t *testing.T) {
	runnerSecrets := map[string]string{"TOKEN": "r"}
	station := Task{Secrets: map[string]string{"DB": "t"}}
	if got := station.DaemonKnobs(nil, runnerSecrets).Secrets; !reflect.DeepEqual(got, map[string]string{"TOKEN": "r", "DB": "t"}) {
		t.Errorf("Station task secrets = %v", got)
	}
	sync := "s1"
	toml := Task{Sync: &sync, Secrets: map[string]string{"DB": "t"}}
	if got := toml.DaemonKnobs(nil, runnerSecrets).Secrets; got != nil {
		t.Errorf("TOML task secrets without the env override = %v, want nil", got)
	}
	toml.OverriddenFields = []string{OverrideEnv}
	if got := toml.DaemonKnobs(nil, runnerSecrets).Secrets; len(got) != 2 {
		t.Errorf("TOML task secrets with the env override = %v, want both", got)
	}
}
