package domain

import "time"

// InstanceOrg is one org in the operator's instance overview.
type InstanceOrg struct {
	ID   string
	Name string
	// CreatedAt is nil for orgs created before it was recorded.
	CreatedAt *time.Time
	Members   int
	Runners   int
}

// InstanceUser is one user in the operator's instance overview.
type InstanceUser struct {
	ID              string
	Email           string
	Name            string
	CreatedAt       time.Time
	EmailVerifiedAt *time.Time
	// LastActiveAt is the newest session activity; nil without a session.
	LastActiveAt *time.Time
}
