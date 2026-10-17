package domain

import "time"

// APITokenPrefix prefixes every org API token so secret scanners and the
// bearer middleware can tell it apart from runner tokens ("rwrun_").
const APITokenPrefix = "rwapi_"

// APIToken mirrors the platform `api_tokens` row. The plaintext is never
// stored; Hash is its SHA-256 hex digest.
type APIToken struct {
	ID          string
	OrgID       string
	Name        string
	Hash        string
	Hint        string
	CreatedBy   string
	Permissions []string
	CreatedAt   time.Time
	LastUsedAt  *time.Time
	ExpiresAt   *time.Time // nil = never expires
}
