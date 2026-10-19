package forwarder

import (
	"maps"
	"slices"

	"github.com/runwisp/station-backend/internal/msg"
)

// ownerKey names one execution of one runner. Keyed by org and runner as well
// as the id so a runner can never claim another's execution.
type ownerKey struct {
	orgID, runnerID, executionID string
}

// noteOwner records connID as the daemon running executionID. A runner can
// have several daemons (connections); log commands (listen, stop, replay,
// search) must reach the one that has the log, which isn't necessarily the
// newest. Learned from acks, updates and the inventory each connection sends
// first; disposable like the rest of the forwarder's state.
//
// Entries come from daemon-chosen IDs, so the map is capped: past
// maxOrgOwners for the org, or maxOwners in all, a new execution isn't noted,
// and its log commands route by the daemon its row records instead, which
// only misses a run whose daemon reconnected under a new fingerprint. The
// org cap keeps one org's flood from using up the station-wide one.
func (f *Forwarder) noteOwner(orgID, runnerID, connID, executionID string) {
	k := ownerKey{orgID, runnerID, executionID}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, known := f.owners[k]; !known {
		if len(f.owners) >= maxOwners || f.orgOwners[orgID] >= maxOrgOwners {
			return
		}
		f.orgOwners[orgID]++
	}
	f.owners[k] = connID
}

// maxOwners caps the owners map: a few MB, far above the runs in flight
// across a whole station. maxOrgOwners caps one org's share of it.
const (
	maxOwners    = 100_000
	maxOrgOwners = 10_000
)

// forgetOwnerLocked deletes k and uncounts it. Caller holds f.mu.
func (f *Forwarder) forgetOwnerLocked(k ownerKey) {
	if _, ok := f.owners[k]; !ok {
		return
	}
	delete(f.owners, k)
	if f.orgOwners[k.orgID]--; f.orgOwners[k.orgID] <= 0 {
		delete(f.orgOwners, k.orgID)
	}
}

// dropOwner forgets a finished execution; from then on its log commands are
// routed by the daemon its row records (msg.RunDaemon).
func (f *Forwarder) dropOwner(orgID, runnerID, executionID string) {
	f.mu.Lock()
	f.forgetOwnerLocked(ownerKey{orgID, runnerID, executionID})
	f.mu.Unlock()
}

// execConn picks the connection for an execution's log command, which only the
// daemon that ran it can answer: the connection that reported it while that
// connection is live; else the one its row records (d), or a live connection
// with the same fingerprint (that daemon reconnected). A run whose row records
// no daemon was never dispatched, so no daemon holds a log for it yet and the
// runner's newest connection is as good as any. A recorded daemon that is gone
// gets nothing: another daemon has no log for the run.
func (f *Forwarder) execConn(orgID, runnerID, executionID string, d msg.RunDaemon) (string, bool) {
	live := f.sender.RunnerConns(orgID, runnerID)
	f.mu.Lock()
	owner, ok := f.owners[ownerKey{orgID, runnerID, executionID}]
	f.mu.Unlock()
	switch {
	case ok && slices.Contains(live, owner):
		return owner, true
	case d.ConnectionID == "":
		if len(live) == 0 {
			return "", false
		}
		return live[0], true
	case slices.Contains(live, d.ConnectionID):
		return d.ConnectionID, true
	case d.Fingerprint != "":
		return f.sender.FingerprintConn(orgID, runnerID, d.Fingerprint)
	}
	return "", false
}

// pruneOwners drops entries whose connection is gone, so a run that never
// reported its end (its daemon died) doesn't stay in memory. Liveness is read
// outside the lock; an entry re-noted meanwhile is kept.
func (f *Forwarder) pruneOwners() {
	f.mu.Lock()
	snapshot := maps.Clone(f.owners)
	f.mu.Unlock()

	// One lookup per runner, not per run: a runner may own thousands.
	type runner struct{ orgID, runnerID string }
	conns := map[runner][]string{}
	var gone []ownerKey
	for k, connID := range snapshot {
		r := runner{k.orgID, k.runnerID}
		live, ok := conns[r]
		if !ok {
			live = f.sender.RunnerConns(k.orgID, k.runnerID)
			conns[r] = live
		}
		if !slices.Contains(live, connID) {
			gone = append(gone, k)
		}
	}
	f.mu.Lock()
	for _, k := range gone {
		if f.owners[k] == snapshot[k] {
			f.forgetOwnerLocked(k)
		}
	}
	f.mu.Unlock()
}
