package domain

import "time"

// AuditActorKind says what made an audited change.
type AuditActorKind string

const (
	// AuditActorUser is a signed-in user's session.
	AuditActorUser AuditActorKind = "user"
	// AuditActorAPIToken is an org API token; the actor user is its creator.
	AuditActorAPIToken AuditActorKind = "api_token"
	// AuditActorSystem is the station itself (no user behind the request).
	AuditActorSystem AuditActorKind = "system"
)

// AuditEntry is what a management service reports about one change it just
// made. Action is "<target kind>.<verb>" (task.update, member.remove, ...).
// Details holds a few small, non-secret facts (a changed name, a role list).
type AuditEntry struct {
	Action     string
	TargetKind string
	TargetID   string
	TargetName string
	Details    map[string]any
}

// AuditEvent is one stored audit log row: an AuditEntry plus who and when.
// ActorUserID is empty for the system actor; ActorIP is the request's client
// IP, empty for the system actor and for events recorded before it was kept.
type AuditEvent struct {
	ID          string
	At          time.Time
	ActorUserID string
	ActorKind   AuditActorKind
	ActorIP     string
	AuditEntry
}

// AuditEventFilter narrows an audit log read. Every empty field matches
// everything. Before is the id of the last event of the previous page.
type AuditEventFilter struct {
	Before       string
	ActorUserID  string
	ActionPrefix string
	TargetKind   string
	TargetIDs    []string // any of them; empty: every target
	Limit        int
}
