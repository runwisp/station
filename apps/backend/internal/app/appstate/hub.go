package appstate

import (
	"github.com/runwisp/station-backend/internal/platform/memstate"
)

// HubStores is the set of state the hub module consumes. Hub is the only
// writer of the connection registry, so it gets the full
// *memstate.ConnectionRegistry (read + write).
type HubStores struct {
	Registry *memstate.ConnectionRegistry
	// AuthCache tells the hub which runner tokens were revoked lately.
	AuthCache *memstate.RunnerAuthCache
}

// NewHubStores builds the Hub bundle from the shared in-memory state.
func NewHubStores(n *State) HubStores {
	return HubStores{Registry: n.registry, AuthCache: n.authCache}
}
