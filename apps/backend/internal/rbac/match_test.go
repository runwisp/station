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

