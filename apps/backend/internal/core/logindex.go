package core

import (
	"context"
	"errors"
)

// LogIndexGate decides per org whether its archived logs are indexed and
// searchable.
type LogIndexGate interface {
	Allowed(ctx context.Context, orgID string) (bool, error)
}

// ErrLogIndexNotEnabled: the org's archived logs are not indexed or
// searchable (LogIndexGate).
var ErrLogIndexNotEnabled = errors.New("core: log index not enabled")
