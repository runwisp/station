package domain

import "time"

// User mirrors the platform `users` row.
type User struct {
	ID              string
	Name            string
	Email           string
	Image           *string
	PasswordHash    *string
	EmailVerifiedAt *time.Time
	CreatedAt       time.Time
	UpdatedAt       time.Time
	// OIDCIssuer and OIDCSubject identify the account at the single sign-on
	// provider once it has signed in that way; both empty otherwise.
	OIDCIssuer  string
	OIDCSubject string
	// LastActiveOrgID is the org the user last switched to; "" when none.
	LastActiveOrgID string
	// PendingEmail is the address the account moves to once the link mailed
	// there is opened, "" when none; the link dies at PendingEmailExpiresAt.
	PendingEmail          string
	PendingEmailExpiresAt *time.Time
}

// TwoFactor is a user's two-factor sign-in, once turned on.
type TwoFactor struct {
	// Secret is the authenticator app's secret, sealed (config.TwoFactorBox).
	Secret string
	// LastStep is the newest time step whose code was used.
	LastStep          int64
	RecoveryCodesLeft int
}

// OrgStatus is an organization's provisioning lifecycle position.
type OrgStatus string

const (
	// OrgProvisioning is the initial status: the platform row exists but the
	// per-org database/migrations/seed may not be complete yet. Such
	// orgs are hidden from login + listing surfaces and a CreateOrg retry
	// re-drives provisioning to completion.
	OrgProvisioning OrgStatus = "provisioning"
	// OrgActive marks a fully provisioned, usable org. Pre-existing rows
	// (created before the status column) default to active.
	OrgActive OrgStatus = "active"
	// OrgDeleting marks an org its owner deleted: hidden from listings, its
	// requests refused, while its data is purged in the background.
	OrgDeleting OrgStatus = "deleting"
	// OrgDeleted is a purged org's tombstone: no data or members left, kept
	// so its id is never handed to a new org.
	OrgDeleted OrgStatus = "deleted"
)

// Gone reports whether the org was deleted (purged or not).
func (s OrgStatus) Gone() bool { return s == OrgDeleting || s == OrgDeleted }

// Organization mirrors the platform `organizations` row.
type Organization struct {
	ID        string
	Name      string
	Status    OrgStatus
	UpdatedAt time.Time
}

// MemberStatus is the lifecycle position of a member within an org.
type MemberStatus string

const (
	MemberActive  MemberStatus = "active"
	MemberInvited MemberStatus = "invited"
)

// Member mirrors the platform `members` row.
type Member struct {
	ID           string
	OrgID        string
	UserID       *string
	InvitedEmail *string
	InvitedName  *string
	// InvitedBy is the user who sent the invite; nil for invites sent before
	// it was recorded. Set on insert only: a reinvite keeps the first sender.
	InvitedBy   *string
	Roles       []string
	Permissions []string
	Status      MemberStatus
	UpdatedAt   time.Time
}

// Verification is a short-lived token used for email/magic-link flows.
type Verification struct {
	ID         string
	Identifier string
	Value      string
	ExpiresAt  time.Time
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// MemberListFilter selects one page of an org's members, in id order.
type MemberListFilter struct {
	// Q is a substring of the user's or the invite's name or email, any case.
	Q string
	// Role is a role id the member holds.
	Role string
	// After is the last id of the previous page; "" for the first.
	After string
	Limit int
}

// MyInvite is a live pending invite addressed to a user's email.
type MyInvite struct {
	ID        string // the pending membership's ID
	OrgID     string
	OrgName   string
	ExpiresAt time.Time
}

// MemberListItem is a membership with its linked user (nil while invited, or
// when the user is gone). The user carries only id, name, email and image.
type MemberListItem struct {
	Member Member
	User   *User
}
