package daemon

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// payloads maps every v1 message type to the generated struct its `data`
// decodes into.
var payloads = map[string]func() any{
	TypeAuthInit:          func() any { return new(AuthInit) },
	TypeAuthChallenge:     func() any { return new(AuthChallenge) },
	TypeAuthProof:         func() any { return new(AuthProof) },
	TypeHello:             func() any { return new(Hello) },
	TypeWelcome:           func() any { return new(Welcome) },
	TypeGoodbye:           func() any { return new(Goodbye) },
	TypePing:              func() any { return new(Empty) },
	TypePong:              func() any { return new(Empty) },
	TypeResult:            func() any { return new(json.RawMessage) }, // per command
	TypeAck:               func() any { return new(Ack) },
	TypeCancel:            func() any { return new(Cancel) },
	TypeAgentUpdate:       func() any { return new(AgentUpdate) },
	TypeAgentStats:        func() any { return new(AgentStats) },
	TypeAgentRestart:      func() any { return new(Empty) },
	TypeAgentUpgrade:      func() any { return new(AgentUpgrade) },
	TypeTasksSync:         func() any { return new(TasksSync) },
	TypeExecutionDispatch: func() any { return new(ExecutionDispatch) },
	TypeExecutionStop:     func() any { return new(ExecutionStop) },
	TypeExecutionUpdate:   func() any { return new(ExecutionUpdate) },
	TypeLogSubscribe:      func() any { return new(LogSubscribe) },
	TypeLogLines:          func() any { return new(LogLines) },
	TypeLogSearch:         func() any { return new(LogSearch) },
	TypeLogSearchHits:     func() any { return new(LogSearchHits) },
	TypeUploadRequest:     func() any { return new(UploadRequest) },
	TypeServiceApply:      func() any { return new(ServiceApply) },
	TypeServiceControl:    func() any { return new(ServiceControl) },
	TypeServiceRemove:     func() any { return new(ServiceRemove) },
	TypeServiceStatus:     func() any { return new(ServiceStatus) },
	TypeUsageSubscribe:    func() any { return new(UsageSubscribe) },
	TypeUsageChunks:       func() any { return new(UsageChunks) },
	TypeUsageReport:       func() any { return new(UsageReport) },
	TypeUsageCurrent:      func() any { return new(Empty) },
}

// specVariants maps an ExecutionSpec `type` to its variant struct.
var specVariants = map[string]func() any{
	"shell":     func() any { return new(ShellSpec) },
	"container": func() any { return new(ContainerSpec) },
	"compose":   func() any { return new(ComposeSpec) },
	"http":      func() any { return new(HTTPSpec) },
	"config":    func() any { return new(ConfigSpec) },
}

// strict decodes data into v, refusing fields the struct doesn't know: a
// fixture field the generated types lack means the types are stale.
func strict(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

// grepTermsFixture holds log:search's term matcher conformance cases, not an
// envelope; internal/logquery's tests run it.
const grepTermsFixture = "log-search-terms.json"

// TestFixturesDecode decodes every golden fixture (testdata/v1, copied from
// the spec by gen-daemon-types.sh): the envelope, its payload, and any
// execution spec inside.
func TestFixturesDecode(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("testdata", "v1", "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no fixtures in testdata/v1 (err %v)", err)
	}
	for _, f := range files {
		if filepath.Base(f) == grepTermsFixture {
			continue
		}
		t.Run(filepath.Base(f), func(t *testing.T) {
			raw, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			var env Envelope
			if err := strict(raw, &env); err != nil {
				t.Fatalf("envelope: %v", err)
			}
			mk, ok := payloads[env.Type]
			if !ok {
				t.Fatalf("unknown message type %q", env.Type)
			}
			data := []byte(env.Data)
			if len(data) == 0 {
				data = []byte("{}")
			}
			payload := mk()
			if err := strict(data, payload); err != nil {
				t.Fatalf("%s payload: %v", env.Type, err)
			}
			for _, spec := range specsOf(payload) {
				checkSpec(t, spec)
			}
		})
	}
}

// TestPayloadsCoverDaemonToStation keeps the payload table and the
// daemon-to-station list in step.
func TestPayloadsCoverDaemonToStation(t *testing.T) {
	for _, typ := range DaemonToStationTypes {
		if _, ok := payloads[typ]; !ok {
			t.Errorf("no payload type for %q", typ)
		}
	}
}

func specsOf(payload any) []ExecutionSpec {
	switch p := payload.(type) {
	case *ExecutionDispatch:
		return []ExecutionSpec{p.Spec}
	case *ServiceApply:
		return []ExecutionSpec{p.Spec}
	case *TasksSync:
		out := make([]ExecutionSpec, 0, len(p.Tasks))
		for _, task := range p.Tasks {
			out = append(out, task.Spec)
		}
		return out
	}
	return nil
}

func checkSpec(t *testing.T, spec ExecutionSpec) {
	t.Helper()
	if len(spec) == 0 || string(spec) == "null" {
		return
	}
	var head struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(spec, &head); err != nil {
		t.Fatalf("spec: %v", err)
	}
	mk, ok := specVariants[head.Type]
	if !ok {
		t.Fatalf("unknown spec type %q", head.Type)
	}
	if err := strict(spec, mk()); err != nil {
		t.Fatalf("spec %s: %v", head.Type, err)
	}
}
