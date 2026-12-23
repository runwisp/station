// SPDX-FileCopyrightText: PoppyCake, s.r.o.
// SPDX-License-Identifier: Apache-2.0

package daemon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// Every spec in the fixtures survives being stored and sent back out.
func TestSpecStoredRoundTrip(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "v1", "tasks_sync.json"))
	if err != nil {
		t.Fatal(err)
	}
	var env struct{ Data TasksSync }
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	for _, task := range env.Data.Tasks {
		if got := WireSpec(StoredScript(task.Spec)); !jsonEqual(got, task.Spec) {
			t.Errorf("%s: round trip\n got %s\nwant %s", task.Name, got, task.Spec)
		}
	}
}

// The editor's bookkeeping, disabled blocks and an empty body stay home.
func TestWireSpecFromEditor(t *testing.T) {
	for _, c := range []struct{ stored, want string }{
		{
			`{"type":"container","script":"x","baseImage":"alpine",
			  "blocks":[{"id":"b1","label":"on","dockerfile":"RUN a","enabled":true,"pinned":true},{"label":"off","dockerfile":"RUN b","enabled":false}],
			  "env":[{"key":"A","value":"1"},{"key":"A","value":"2"}],
			  "volumes":[{"host":"/h","container":"/c","readonly":true}]}`,
			`{"type":"container","script":"x","baseImage":"alpine","blocks":[{"label":"on","dockerfile":"RUN a"}],
			  "env":{"A":"2"},"volumes":[{"host":"/h","container":"/c","readOnly":true}]}`,
		},
		{
			`{"type":"http","method":"GET","url":"https://x","body":{"kind":"none"}}`,
			`{"type":"http","method":"GET","url":"https://x"}`,
		},
		{
			`{"type":"http","method":"POST","url":"https://x","body":{"kind":"formData","fields":[{"key":"a","value":"1"}]}}`,
			`{"type":"http","method":"POST","url":"https://x","body":{"kind":"form","fields":[{"key":"a","value":"1"}]}}`,
		},
		{ // a raw Dockerfile replaces the image and blocks the editor keeps
			`{"type":"container","script":"x","baseImage":"alpine","blocks":[{"label":"on","dockerfile":"RUN a","enabled":true}],"dockerfile":"FROM b"}`,
			`{"type":"container","script":"x","dockerfile":"FROM b"}`,
		},
		{`{"type":"shell","script":"x"}`, `{"type":"shell","script":"x"}`},
		{ // a body kind this station doesn't know is shown and sent as is
			`{"type":"http","method":"POST","url":"https://x","body":{"kind":"multipart","fields":[{"key":"a","value":"1"}]}}`,
			`{"type":"http","method":"POST","url":"https://x","body":{"kind":"multipart","fields":[{"key":"a","value":"1"}]}}`,
		},
	} {
		if got := WireSpec(json.RawMessage(c.stored)); !jsonEqual(got, json.RawMessage(c.want)) {
			t.Errorf("WireSpec(%s)\n got %s\nwant %s", c.stored, got, c.want)
		}
	}
}

func jsonEqual(a, b json.RawMessage) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	ja, _ := json.Marshal(x)
	jb, _ := json.Marshal(y)
	return string(ja) == string(jb)
}

// A body kind this station doesn't know keeps its fields once stored.
func TestStoredScriptUnknownBodyKind(t *testing.T) {
	spec := json.RawMessage(`{"type":"http","method":"POST","url":"https://x","body":{"kind":"multipart","fields":[{"key":"a","value":"1"}]}}`)
	if got := WireSpec(StoredScript(spec)); !jsonEqual(got, spec) {
		t.Fatalf("round trip\n got %s\nwant %s", got, spec)
	}
}

// Knobs the protocol refuses are left out; without any left there are no options.
func TestRunOptionsChecked(t *testing.T) {
	bad := RunOptions{GracefulStopMs: new(-1), LogMaxBytes: -1, LogOnFull: "explode"}
	if got := bad.Checked(); got != nil {
		t.Errorf("Checked of refused knobs = %+v, want nil", got)
	}
	bad.Failures = []string{}
	if got := bad.Checked(); got == nil || got.GracefulStopMs != nil || got.LogMaxBytes != 0 || got.LogOnFull != "" {
		t.Errorf("Checked = %+v, want only the empty failures list", got)
	}
	good := RunOptions{GracefulStopMs: new(0), LogMaxBytes: 5, LogOnFull: LogOnFullValues[0]}
	if got := good.Checked(); got == nil || *got.GracefulStopMs != 0 || got.LogMaxBytes != 5 || got.LogOnFull != LogOnFullValues[0] {
		t.Errorf("Checked = %+v, want it unchanged", got)
	}
}
