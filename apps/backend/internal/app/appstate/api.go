package appstate

import (
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/platform/httpx"
	"github.com/runwisp/station-backend/internal/platform/memstate"
)

// APIStores is the set of state ports the api module consumes. RateLimiter
// is always non-nil here; apiapp decides whether to mount it (the
// rate-limit-disabled escape hatch stays in apiapp so the operator warning logs
// there).
type APIStores struct {
	Sessions        core.SessionStore
	Idempotency     *memstate.IdempotencyStore
	RunnerAuthCache *memstate.RunnerAuthCache
	RateLimiter     httpx.RateLimiter
	LiveRegistry    LiveRegistry
	// Wake lets API mutations bump an org's scheduler wake directly instead of
	// relying only on the lossy events.schedule publish.
	Wake *memstate.WakeIndex
}

// NewAPIStores builds the API bundle from the shared in-memory state.
func NewAPIStores(n *State) APIStores {
	return APIStores{
		Sessions:        n.sessions,
		Idempotency:     n.idemp,
		RunnerAuthCache: n.authCache,
		RateLimiter:     n.rateLimiter,
		LiveRegistry:    n.registry,
		Wake:            n.wake,
	}
}
