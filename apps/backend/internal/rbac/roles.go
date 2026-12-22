package rbac

// DefaultRole is a seed role created in every new org. Each entry maps to a
// `roles` row in the platform DB.
type DefaultRole struct {
	Name        string
	Description string
	Permissions []string
}

// DefaultOrgRoles is the seed role set for new organizations, ported from
// packages/station-common/src/roles.ts.
var DefaultOrgRoles = []DefaultRole{
	{
		Name:        "Owner",
		Description: "Full access to all resources",
		Permissions: []string{"*"},
	},
	// Every role below Owner sees everything, so each one up the ladder
	// only adds what it may change. Free orgs can't create roles, so these
	// are the only choices they have.
	{
		Name:        "Developer",
		Description: "Sees everything; creates and edits tasks, runners and check-ins",
		Permissions: []string{"*.read", "tasks.*", "runners.*", "checkins.*"},
	},
	{
		Name:        "Operator",
		Description: "Sees everything; starts, stops and restarts runs and services",
		Permissions: []string{"*.read", "tasks.run.start", "tasks.run.inputs", "tasks.run.stop", "tasks.run.restart"},
	},
	{
		Name:        "Viewer",
		Description: "Sees everything, changes nothing",
		Permissions: []string{"*.read"},
	},
}
