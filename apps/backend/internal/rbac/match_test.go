package rbac

import (
	"slices"
	"testing"
)

func TestMatch(t *testing.T) {
	cases := []struct {
		name    string
		pattern string
		perm    string
		want    bool
	}{
		{"star matches anything", "*", "tasks.read", true},
		{"star matches empty", "*", "", true},
		{"prefix match exact root", "tasks.*", "tasks.read", true},
		{"prefix match deep", "tasks.*", "tasks.scopes.write", true},
		{"prefix match needs dot", "tasks.*", "tasksRead", false},
		{"prefix match itself excluded", "tasks.*", "tasks", false},
		{"suffix match shallow", "*.read", "tasks.read", true},
		{"suffix match deep", "*.read", "org.members.read", true},
		{"suffix match needs dot", "*.read", "tasksread", false},
		{"exact match true", "tasks.read", "tasks.read", true},
		{"exact match false", "tasks.read", "tasks.write", false},
		{"non-match different domain", "tasks.*", "runners.read", false},
		{"non-match different suffix", "*.read", "tasks.write", false},
		{"empty pattern matches empty", "", "", true},
		{"empty pattern non-match", "", "x", false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Match(c.pattern, c.perm); got != c.want {
				t.Fatalf("Match(%q, %q) = %v, want %v", c.pattern, c.perm, got, c.want)
			}
		})
	}
}

func TestHasPermission(t *testing.T) {
	owner := []string{"*"}
	dev := []string{"tasks.*", "runners.*"}
	guest := []string{"*.read", "*.view", "*.list", "*.get"}

	cases := []struct {
		name     string
		granted  []string
		required string
		want     bool
	}{
		{"owner gets org.manage", owner, "org.manage", true},
		{"dev gets tasks.run", dev, "tasks.run", true},
		{"dev denied members", dev, "members.read", false},
		{"guest gets tasks.read", guest, "tasks.read", true},
		{"guest denied tasks.run", guest, "tasks.run", false},
		{"empty granted denies", nil, "tasks.read", false},
		{"parent covers child", []string{"tasks.run"}, "tasks.run.stop", true},
		{"node wildcard covers child", []string{"tasks.run.*"}, "tasks.run.stop", true},
		{"child does not cover sibling", []string{"tasks.run.start"}, "tasks.run.stop", false},
		{"no partial-segment match", []string{"tasks.run"}, "tasks.runx", false},
		{"scoped parent covers scoped child", []string{"tasks.[t1].run"}, "tasks.[t1].run.stop", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := HasPermission(c.granted, c.required); got != c.want {
				t.Fatalf("HasPermission(%v, %q) = %v, want %v", c.granted, c.required, got, c.want)
			}
		})
	}
}

func TestSystemPermissionsCatalogShape(t *testing.T) {
	seen := map[string]bool{}
	for _, sp := range SystemPermissions {
		if seen[sp.ID] || !ValidatePermission(sp.ID) {
			t.Errorf("catalog entry %q is a duplicate or invalid", sp.ID)
		}
		seen[sp.ID] = true
	}
	// Every parent is a node of the catalog and no leaf is a parent: routes
	// require leaves, and a leaf with children would hide them.
	for parent := range ParentLabels {
		if seen[parent] || !ValidatePermission(parent) {
			t.Errorf("parent %q is a leaf or no node of the catalog", parent)
		}
	}
}

func TestDefaultOrgRoles(t *testing.T) {
	if len(DefaultOrgRoles) != 4 {
		t.Fatalf("expected 4 default roles, got %d", len(DefaultOrgRoles))
	}
	want := map[string]int{"Owner": 1, "Developer": 3, "Operator": 5, "Viewer": 1}
	for _, r := range DefaultOrgRoles {
		if got, ok := want[r.Name]; !ok || got != len(r.Permissions) {
			t.Fatalf("role %q: permissions count = %d, want %d", r.Name, len(r.Permissions), want[r.Name])
		}
		// A seeded role must be savable as is: role updates validate.
		for _, p := range r.Permissions {
			if !ValidatePermission(p) {
				t.Errorf("role %q grants %q, which ValidatePermission rejects", r.Name, p)
			}
		}
	}
}

func TestHasPermissionRunnerTasks(t *testing.T) {
	const req = "runners.[r1].tasks.run"
	cases := []struct {
		name    string
		granted []string
		want    bool
	}{
		{"exact grant", []string{"runners.[r1].tasks.run"}, true},
		{"runner tasks wildcard", []string{"runners.[r1].tasks.*"}, true},
		{"global task verb", []string{"tasks.run"}, true},
		{"tasks group", []string{"tasks.*"}, true},
		{"owner", []string{"*"}, true},
		{"other runner", []string{"runners.[r2].tasks.run"}, false},
		{"other verb", []string{"runners.[r1].tasks.read"}, false},
		{"runners group does not cover tasks", []string{"runners.*"}, false},
		{"runner manage does not cover tasks", []string{"runners.[r1].manage"}, false},
		{"scoped runner wildcard does not cover tasks", []string{"runners.[r1].*"}, false},
		{"single task grant", []string{"tasks.[t1].run"}, false},
	}
	for _, c := range cases {
		if got := HasPermission(c.granted, req); got != c.want {
			t.Errorf("%s: HasPermission(%v, %q) = %v, want %v", c.name, c.granted, req, got, c.want)
		}
	}
}

func TestTaskScope(t *testing.T) {
	if s := TaskScope([]string{"tasks.*"}, "tasks.read"); s != nil {
		t.Fatalf("global grant scoped to %+v", s)
	}
	if s := TaskScope([]string{"tasks.[t1].run", "tasks.[t2].run.start"}, "tasks.run.stop"); !slices.Equal(s.TaskIDs, []string{"t1"}) {
		t.Fatalf("parent grant scope = %+v", s)
	}
	s := TaskScope([]string{"tasks.[t1].read", "tasks.[t2].*", "tasks.[t3].run", "runners.[r1].tasks.read", "runners.[r2].tasks.run"}, "tasks.read")
	if !slices.Equal(s.TaskIDs, []string{"t1", "t2"}) || !slices.Equal(s.RunnerIDs, []string{"r1"}) {
		t.Fatalf("scope = %+v", s)
	}
	if !s.Allows("t9", "r1") || s.Allows("t3", "r2") {
		t.Fatal("Allows disagrees with the scope")
	}
	if !TaskScope([]string{"runners.*"}, "tasks.read").Empty() {
		t.Fatal("runners.* granted task scope")
	}
}

func TestLogReadTasks(t *testing.T) {
	for _, global := range [][]string{{"logs.read"}, {"*.read"}, {"logs.*"}} {
		if all, ids := LogReadTasks(global); !all || ids != nil {
			t.Fatalf("%v: all=%v ids=%v", global, all, ids)
		}
	}
	all, ids := LogReadTasks([]string{"logs.[t1].read", "logs.[t2].*", "logs.[t3].write", "tasks.[t4].read", "tasks.read"})
	if all || !slices.Equal(ids, []string{"t1", "t2"}) {
		t.Fatalf("all=%v ids=%v", all, ids)
	}
}

func TestNotificationScope(t *testing.T) {
	for _, global := range [][]string{{"*.read"}, {"tasks.read", "runners.*"}, {"*"}} {
		if s := NotificationScope(global); s != nil {
			t.Fatalf("%v scoped to %+v", global, s)
		}
	}
	s := NotificationScope([]string{"notifications.read", "tasks.[t1].read", "runners.[r1].tasks.read", "runners.[r2].read", "runners.[r3].*", "runners.[r4].tasks.*"})
	if s == nil || !slices.Equal(s.Tasks.TaskIDs, []string{"t1"}) || s.AllRunners || !slices.Equal(s.RunnerIDs, []string{"r2", "r3"}) {
		t.Fatalf("scope = %+v", s)
	}
	for _, c := range []struct {
		task, runner string
		want         bool
	}{
		{"t1", "rx", true}, {"t2", "r1", true}, {"t2", "r2", false}, {"", "r2", true},
		{"", "r1", false}, {"", "r4", false}, {"", "", true},
	} {
		if got := s.Allows(c.task, c.runner); got != c.want {
			t.Fatalf("Allows(%q, %q) = %v, want %v", c.task, c.runner, got, c.want)
		}
	}
	// Reading every runner but no task still hides task rows.
	if s := NotificationScope([]string{"runners.read"}); s == nil || !s.AllRunners || s.Allows("t1", "r1") || !s.Allows("", "r1") {
		t.Fatalf("runners.read scope = %+v", s)
	}
}

func TestPermissionLabel(t *testing.T) {
	for in, want := range map[string]string{
		"*":                  "Owner (every permission)",
		"members.manage":     "Manage members",
		"tasks.run.*":        "Control runs",
		"tasks.run.stop":     "Stop runs and services",
		"tasks.*":            "every Tasks permission",
		"tasks.[01ABC].run":  "tasks.[01ABC].run",
		"notifications.read": "View notifications",
	} {
		if got := PermissionLabel(in); got != want {
			t.Errorf("PermissionLabel(%q) = %q, want %q", in, got, want)
		}
	}
}
