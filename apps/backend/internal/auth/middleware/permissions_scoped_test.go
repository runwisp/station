package middleware

import (
	"context"
	"errors"
	"testing"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/rbac"
)

func TestPermitted(t *testing.T) {
	scopedTask := []string{"tasks.[abc].read"}
	globalRead := []string{"tasks.read"}

	cases := []struct {
		name       string
		granted    []string
		required   string
		resourceID string
		want       bool
	}{
		{"global grant, scoped route", globalRead, "tasks.read", "abc", true},
		{"global grant, list route (no id)", globalRead, "tasks.read", "", true},
		{"scoped grant matches id", scopedTask, "tasks.read", "abc", true},
		{"scoped grant wrong id", scopedTask, "tasks.read", "xyz", false},
		{"scoped grant, list route (no id) denied", scopedTask, "tasks.read", "", false},
		{"scoped grant wrong verb", scopedTask, "tasks.manage", "abc", false},
		{"wildcard grant covers scoped route", []string{"tasks.*"}, "tasks.read", "abc", true},
		{"no grant", nil, "tasks.read", "abc", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := permitted(c.granted, c.required, c.resourceID); got != c.want {
				t.Fatalf("permitted(%v, %q, %q) = %v, want %v", c.granted, c.required, c.resourceID, got, c.want)
			}
		})
	}
}

func TestScopedPermission(t *testing.T) {
	cases := []struct {
		required   string
		resourceID string
		want       string
		ok         bool
	}{
		{"tasks.read", "abc", "tasks.[abc].read", true},
		{"runners.manage", "n1", "runners.[n1].manage", true},
		{"tasks.read", "", "", false},        // list route, no id
		{"tasks.[x].read", "abc", "", false}, // already scoped, not two-segment
		{"admin", "abc", "", false},          // no dot
		{"tasks.manage", "A].x", "", false},  // would close the brackets early
		{"tasks.read", "a*", "", false},      // never an ID
	}
	for _, c := range cases {
		got, ok := scopedPermission(c.required, c.resourceID)
		if got != c.want || ok != c.ok {
			t.Fatalf("scopedPermission(%q, %q) = (%q, %v), want (%q, %v)", c.required, c.resourceID, got, ok, c.want, c.ok)
		}
	}
}

// fakeExecTasks maps runner/run pairs to their task.
type fakeExecTasks map[[2]string]string

func (f fakeExecTasks) ExecutionTaskID(_ context.Context, _, runnerID, runID string) (string, error) {
	if t, ok := f[[2]string{runnerID, runID}]; ok {
		return t, nil
	}
	return "", errors.New("run not found")
}

// RunnerTaskID resolves task "t1" by its name "job" on runner "r1".
func (f fakeExecTasks) RunnerTaskID(_ context.Context, _, runnerID, ref string) (string, error) {
	if runnerID == "r1" && (ref == "t1" || ref == "job") {
		return "t1", nil
	}
	return "", errors.New("task not found")
}

// A grant scoped to a task covers the run routes of that task's runs, which
// name {runnerId}/{runId} but no {taskId}; logs.[task].read covers its logs.
func TestPermittedResolvesTheRunsTask(t *testing.T) {
	runs := fakeExecTasks{{"r1", "e1"}: "t1"}
	params := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	runRoute := params(map[string]string{"runnerId": "r1", "runId": "e1"})
	cases := []struct {
		name     string
		granted  []string
		required string
		param    func(string) string
		want     bool
	}{
		{"task-scoped run stops its run", []string{"tasks.[t1].run"}, "tasks.run", runRoute, true},
		{"task-scoped wildcard", []string{"tasks.[t1].*"}, "tasks.read", runRoute, true},
		{"other task's run", []string{"tasks.[t2].run"}, "tasks.run", runRoute, false},
		{"run of another runner", []string{"tasks.[t1].run"}, "tasks.run", params(map[string]string{"runnerId": "r2", "runId": "e1"}), false},
		{"task-scoped logs", []string{"logs.[t1].read"}, "logs.read", runRoute, true},
		{"task read is not logs read", []string{"tasks.[t1].read"}, "logs.read", runRoute, false},
		{"logs on the task route", []string{"logs.[t1].read"}, "logs.read", params(map[string]string{"taskId": "t1"}), true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sess := core.Session{ActiveOrgID: "o1", Permissions: c.granted}
			if got := Permitted(context.Background(), nil, runs, sess, c.required, c.param); got != c.want {
				t.Fatalf("Permitted(%v, %q) = %v, want %v", c.granted, c.required, got, c.want)
			}
		})
	}
}

// Every group the middleware enforces scoped grants for is one rbac accepts,
// and the other way round.
func TestScopedParamMatchesRBAC(t *testing.T) {
	if len(scopedParam) != len(rbac.ScopedGroups) {
		t.Fatalf("scopedParam %v vs rbac.ScopedGroups %v", scopedParam, rbac.ScopedGroups)
	}
	for g := range scopedParam {
		if !rbac.ScopedGroups[g] {
			t.Errorf("group %q enforced but not accepted by rbac", g)
		}
	}
}
