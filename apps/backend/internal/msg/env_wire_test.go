package msg

import (
	"testing"

	"github.com/runwisp/station-backend/internal/platform/wire"
)

// An empty env survives the bus: it clears the daemon task's env, which an
// absent one doesn't.
func TestEnvSurvivesTheBus(t *testing.T) {
	for _, env := range []map[string]string{nil, {}} {
		raw, err := wire.Encode(ExecutionDispatchCmd{Env: env})
		if err != nil {
			t.Fatal(err)
		}
		var got ExecutionDispatchCmd
		if err := wire.Decode(raw, &got); err != nil {
			t.Fatal(err)
		}
		if (got.Env == nil) != (env == nil) {
			t.Errorf("env %#v came back as %#v", env, got.Env)
		}
	}
}
