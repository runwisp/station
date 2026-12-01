package router

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/protocol/daemon"
)

// An inline dispatch sends its declared params in order, with the kind and
// type the daemon reads an unset one as.
func TestBuildDispatch_InlineParams(t *testing.T) {
	cmd := dispatchCmd()
	cmd.Params = []msg.RunnerTaskParam{
		{Key: "who", Required: true},
		{Key: "level", Kind: "option", Type: "number", Default: new("3"), Choices: []string{"1", "3"}},
	}
	d := buildDispatch(cmd)
	if len(d.Params) != 2 || d.Params[0].Key != "who" || d.Params[0].Kind != daemon.ParamKindArg ||
		d.Params[0].Type != daemon.ParamTypeString || !d.Params[0].Required ||
		d.Params[1].Kind != daemon.ParamKindOption || d.Params[1].Type != daemon.ParamTypeNumber || *d.Params[1].Default != "3" {
		t.Fatalf("params = %+v", d.Params)
	}
	raw, _ := json.Marshal(d)
	want := `"params":[{"key":"who","kind":"arg","type":"string","required":true},{"key":"level","kind":"option","type":"number","default":"3","choices":["1","3"]}]`
	if !strings.Contains(string(raw), want) {
		t.Fatalf("wire = %s", raw)
	}
}

// A config spec sends no params, so the field is absent from the wire.
func TestBuildDispatch_ConfigSendsNoParams(t *testing.T) {
	raw, _ := json.Marshal(buildDispatch(msg.ExecutionDispatchCmd{ExecutionID: "e", Script: json.RawMessage(`{"type":"config"}`)}))
	if strings.Contains(string(raw), `"params"`) {
		t.Fatalf("wire = %s", raw)
	}
}
