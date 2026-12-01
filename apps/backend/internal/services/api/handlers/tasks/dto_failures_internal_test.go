package taskshandlers

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/runwisp/station-backend/internal/domain"
)

// failures marshals as null for the default policy and [] for "nothing
// fails": unlike other DTO slices, nil is not folded into [].
func TestTaskDTOFailuresNullVersusEmpty(t *testing.T) {
	for _, tc := range []struct {
		failures []string
		want     string
	}{{nil, `"failures":null`}, {[]string{}, `"failures":[]`}} {
		raw, err := json.Marshal(toTaskDTO(domain.Task{Failures: tc.failures}))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), tc.want) {
			t.Errorf("failures %#v: %s lacks %s", tc.failures, raw, tc.want)
		}
	}
}
