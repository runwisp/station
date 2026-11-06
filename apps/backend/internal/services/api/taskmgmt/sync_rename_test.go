package taskmgmt

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/runwisp/station-backend/internal/domain"
)

// A renamed task pairs with its old row by script value, key order aside;
// a script two dropped tasks share pairs neither. Many renames at once pair
// each with its own (the index replaced a quadratic scan).
func TestMatchRenamesByScript(t *testing.T) {
	sync := "h"
	task := func(id, name, script string) domain.Task {
		return domain.Task{ID: id, Name: name, Sync: &sync, ResolvedScript: json.RawMessage(script)}
	}
	byName := map[string]domain.Task{
		"old":   task("1", "old", `{"a":2,"b":1}`),
		"twinA": task("2", "twinA", `{"x":1}`),
		"twinB": task("3", "twinB", `{"x":1}`),
	}
	items := []SyncTaskInput{
		{Name: "new", Script: json.RawMessage(`{ "b": 1, "a": 2 }`)},
		{Name: "twinC", Script: json.RawMessage(`{"x":1}`)},
	}
	const n = 5000
	for i := range n {
		script := fmt.Sprintf(`{"cmd":"run %d"}`, i)
		byName[fmt.Sprintf("was%d", i)] = task(fmt.Sprintf("t%d", i), fmt.Sprintf("was%d", i), script)
		items = append(items, SyncTaskInput{Name: fmt.Sprintf("now%d", i), Script: json.RawMessage(script)})
	}
	matchRenames(items, byName)
	if got := byName["new"].ID; got != "1" {
		t.Errorf("renamed task: byName[new].ID = %q, want 1", got)
	}
	if _, ok := byName["twinC"]; ok {
		t.Error("an ambiguous script paired")
	}
	for i := range n {
		if got := byName[fmt.Sprintf("now%d", i)].ID; got != fmt.Sprintf("t%d", i) {
			t.Fatalf("now%d paired with %q", i, got)
		}
	}
}
