package taskshandlers

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/runwisp/station-backend/internal/domain"
)

// A task's JSON names its secrets and never carries a sealed value.
func TestTaskDTOSecretsAreNamesOnly(t *testing.T) {
	b, err := json.Marshal(toTaskDTO(domain.Task{
		Secrets:         map[string]string{"TOKEN": "v1:SEALEDVALUE"},
		TOMLSecretNames: []string{"DB"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if strings.Contains(s, "SEALEDVALUE") {
		t.Fatalf("sealed value in %s", s)
	}
	if !strings.Contains(s, `"secrets":[{"name":"TOKEN","source":"station"},{"name":"DB","source":"toml"}]`) {
		t.Fatalf("secrets missing from %s", s)
	}
	if b, _ := json.Marshal(toTaskDTO(domain.Task{})); !strings.Contains(string(b), `"secrets":[]`) {
		t.Fatalf("no secrets should be [], got %s", b)
	}
}
