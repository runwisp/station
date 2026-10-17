package domain

import "time"

// Role mirrors the platform `roles` row.
type Role struct {
	ID          string
	OrgID       string
	Name        string
	Description string
	Permissions []string
	UpdatedAt   time.Time
}

// Permission is a single entry in the system catalog (port of
// packages/station-common/src/permissions.ts SYSTEM_PERMISSIONS).
type Permission struct {
	ID    string
	Label string
	Group string
}

// RoleHolders counts the members holding a role. Members includes pending
// invites, as a role still held can't be deleted; Invited is how many of
// them are pending invites.
type RoleHolders struct {
	Members int
	Invited int
}
