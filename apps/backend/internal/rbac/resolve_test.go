package rbac

import "testing"

func TestValidatePermission_Scoped(t *testing.T) {
	cases := []struct {
		name string
		perm string
		want bool
	}{
		// existing flat / wildcard forms still work
		{"star", "*", true},
		{"exact catalog", "tasks.read", true},
		{"group wildcard", "tasks.*", true},
		{"verb wildcard", "*.read", true},
		{"empty", "", false},
		{"unknown exact", "tasks.bogus", false},
		{"parent node", "tasks.run", true},
		{"leaf", "tasks.run.stop", true},
		{"node wildcard", "tasks.run.*", true},
		{"unknown leaf", "tasks.run.bogus", false},
		{"bare group", "tasks", false},
		{"leaf verb wildcard", "*.restart", true},
		{"scoped leaf", "tasks.[abc123].run.stop", true},
		{"runner-scoped leaf", "runners.[r1].tasks.run.stop", true},

		// per-resource grants: valid iff group.verb is a catalog entry
		{"scoped task read", "tasks.[abc123].read", true},
		{"scoped task run", "tasks.[abc123].run", true},
		{"scoped task manage", "tasks.[abc123].manage", true},
		{"runner-scoped task run", "runners.[r1].tasks.run", true},
		{"runner-scoped task wildcard", "runners.[r1].tasks.*", true},
		{"runner-scoped task bad verb", "runners.[r1].tasks.bogus", false},
		{"scoped runner read", "runners.[node-1].read", true},
		{"scoped runner manage", "runners.[node-1].manage", true},

		{"scoped bad verb", "tasks.[abc123].bogus", false},
		{"scoped empty id", "tasks.[].read", false},
		{"scoped unknown group", "widgets.[x].read", false},
		{"scoped runner run (no catalog entry)", "runners.[x].run", false},
		{"scoped logs read (per task)", "logs.[abc123].read", true},
		{"scoped members (not enforced)", "members.[u1].read", false},
		{"scoped notifications (not enforced)", "notifications.[n1].manage", false},
		{"scoped org (not enforced)", "org.[o1].read", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ValidatePermission(c.perm); got != c.want {
				t.Fatalf("ValidatePermission(%q) = %v, want %v", c.perm, got, c.want)
			}
		})
	}
}
