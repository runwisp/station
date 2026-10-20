package wsserver

import (
	"encoding/json"
	"testing"

	"github.com/runwisp/station-backend/internal/protocol/daemon"
)

// encodeFrame's spliced envelope is the one json.Marshal builds.
func TestEncodeFrame_MatchesMarshal(t *testing.T) {
	for _, c := range []struct {
		env  daemon.Envelope
		data any
	}{
		{daemon.Envelope{Type: daemon.TypePong}, nil},
		{daemon.Envelope{Type: daemon.TypeAck}, daemon.Ack{Seq: 7}},
		{daemon.Envelope{Type: daemon.TypeResult, ReplyTo: "d<1>"}, daemon.TasksSyncResult{Total: 1}},
		{daemon.Envelope{Type: daemon.TypeResult, ReplyTo: "d2", Error: Refusal(daemon.ErrorCodeBusy, "later", true)}, nil},
		{daemon.Envelope{Type: daemon.TypeExecutionDispatch, ID: "s\"2", Requires: []string{"exec.shell"}}, json.RawMessage(`{ "a" : 1 }`)},
	} {
		got, err := encodeFrame(c.env, c.data)
		if err != nil {
			t.Fatal(err)
		}
		want := c.env
		if c.data != nil {
			want.Data, _ = json.Marshal(c.data)
		}
		wantRaw, _ := json.Marshal(want)
		if string(got) != string(wantRaw) {
			t.Errorf("%s: got %s, want %s", c.env.Type, got, wantRaw)
		}
	}
}
