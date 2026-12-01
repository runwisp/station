package dispatch

import (
	"encoding/json"
	"testing"

	"github.com/runwisp/station-backend/internal/domain"
)

// An inline run sends its declared params in declaration order; a config
// spec sends none, since the daemon's own task declares its own.
func TestDispatchParams(t *testing.T) {
	def := domain.InputDefinition{
		"level": {Kind: domain.TaskParamOption, Type: domain.TaskParamTypeNumber, Order: 1},
		"who":   {Order: 0, Required: true},
	}
	inline := json.RawMessage(`{"type":"shell","script":"true"}`)
	got := dispatchParams(inline, def, nil)
	if len(got) != 2 || got[0].Key != "who" || !got[0].Required || got[1].Key != "level" || got[1].Kind != "option" || got[1].Type != "number" {
		t.Fatalf("params = %+v", got)
	}
	if dispatchParams(json.RawMessage(`{"type":"config","taskName":"t"}`), def, map[string]string{"x": "1"}) != nil {
		t.Error("config spec sent params")
	}
	if dispatchParams(inline, nil, nil) != nil {
		t.Error("task without params sent some")
	}
	// An undeclared value is sent as an env param, after the declared ones.
	got = dispatchParams(inline, def, map[string]string{"who": "a", "STALE": "b"})
	if len(got) != 3 || got[2].Key != "STALE" || got[2].Kind != "env" {
		t.Fatalf("params with stale value = %+v", got)
	}
}
