package router

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/protocol/daemon"
)

// Secrets ride the run options and require exec.secrets: a daemon without
// it refuses the run for good, as does a station that can't decrypt them.
func TestDispatch_Secrets(t *testing.T) {
	sender := newFakeSender()
	sender.addRunner("org-1", "rnr-1", "c-1")
	r, pub := newRouterForTest(sender)
	cmd := dispatchCmd()
	cmd.Secrets = map[string]string{"TOKEN": "hunter2"}
	if err := r.dispatchBytes(encode(t, cmd)); err != nil {
		t.Fatal(err)
	}
	if ev := pub.Events()[0].Payload.(msg.ExecutionDiagnosticEvent); !ev.Fatal || !strings.Contains(ev.Message, daemon.FeatureSecrets) {
		t.Fatalf("old daemon: diagnostic = %+v", ev)
	}

	sender.features[daemon.FeatureSecrets] = true
	if err := r.dispatchBytes(encode(t, cmd)); err != nil {
		t.Fatal(err)
	}
	if d := sender.only(t).cmd.Data.(daemon.ExecutionDispatch); d.Options.Secrets["TOKEN"] != "hunter2" {
		t.Fatalf("options = %+v", d.Options)
	}

	cmd.SecretsUnreadable = []string{"TOKEN"}
	if err := r.dispatchBytes(encode(t, cmd)); err != nil {
		t.Fatal(err)
	}
	if ev := pub.Events()[len(pub.Events())-1].Payload.(msg.ExecutionDiagnosticEvent); !ev.Fatal || ev.Code != codeSecretsUnreadable || !strings.Contains(ev.Message, "TOKEN") {
		t.Fatalf("unreadable: diagnostic = %+v", ev)
	}
}

func TestSecretsFeatures(t *testing.T) {
	http := json.RawMessage(`{"type":"http","method":"GET","url":"https://x/${HOST}/$${TOKEN}/${UNSET}"}`)
	for _, tc := range []struct {
		spec    json.RawMessage
		env     map[string]string
		secrets map[string]string
		want    string
	}{
		{json.RawMessage(`{"type":"shell"}`), nil, nil, "exec.shell"},
		{json.RawMessage(`{"type":"shell"}`), nil, map[string]string{"A": "x"}, "exec.shell exec.secrets"},
		{http, nil, nil, "exec.http"},
		{http, map[string]string{"TOKEN": "x", "UNSET2": "y"}, nil, "exec.http"}, // escaped or not referenced
		{http, map[string]string{"HOST": "h"}, nil, "exec.http exec.secrets"},
	} {
		if got := strings.Join(daemon.SecretsFeatures(tc.spec, tc.env, tc.secrets), " "); got != tc.want {
			t.Errorf("%s env %v secrets %v: %q, want %q", tc.spec, tc.env, tc.secrets, got, tc.want)
		}
	}
}
