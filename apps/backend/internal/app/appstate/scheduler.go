package appstate

import (
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/platform/memstate"
)

// SchedulerStores is the set of state the scheduler module consumes.
type SchedulerStores struct {
	Wake        *memstate.WakeIndex
	Concurrency *memstate.ConcurrencyChecker
	Registry    *memstate.ConnectionRegistry
	// Machines feeds the license meter: the live daemons across every org.
	Machines    core.LiveMachineLister
	FirstCycles *memstate.FirstCycles
	NotifyDedup *memstate.NotifyDedup
}

// NewSchedulerStores builds the Scheduler bundle from the shared in-memory
// state.
func NewSchedulerStores(n *State) SchedulerStores {
	return SchedulerStores{
		Wake:        n.wake,
		Concurrency: n.conc,
		Registry:    n.registry,
		Machines:    n.registry,
		FirstCycles: n.firstCycles,
		NotifyDedup: n.notify,
	}
}
