package memstate

import (
	"context"
	"slices"
	"strings"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
)

// SetServiceStatus records one daemon's latest supervisor snapshot of a
// service, kept while its connection is live (state removed forgets it), and
// best-effort publishes the combined status for live dashboard patches: state
// removed when no daemon reports the service any more.
func (r *ConnectionRegistry) SetServiceStatus(ctx context.Context, orgID, runnerID string, from domain.ServiceReporter, st domain.ServiceStatus) error {
	st.ReportedAt = r.now().UTC()
	k := svcKey(orgID, runnerID, st.TaskID)
	r.mu.Lock()
	switch {
	case st.State == domain.ServiceStateRemoved:
		delete(r.svcStatus[k], from.Key)
	case r.svcStatus[k] == nil:
		r.svcStatus[k] = map[string]svcRecord{from.Key: {status: st, connID: from.ConnectionID}}
	default:
		r.svcStatus[k][from.Key] = svcRecord{status: st, connID: from.ConnectionID}
	}
	combined, ok := r.serviceStatus(orgID, runnerID, st.TaskID)
	r.mu.Unlock()
	if !ok {
		combined = domain.ServiceStatus{TaskID: st.TaskID, State: domain.ServiceStateRemoved, ReportedAt: st.ReportedAt}
	}
	if r.publisher != nil {
		_ = r.publisher.Publish(ctx, msg.TopicServiceStatus(orgID), msg.NewServiceStatusEvent(orgID, runnerID, combined))
	}
	return nil
}

// GetServiceStatus returns a service's latest status combined over the
// daemons reporting it, ok=false when none has a live snapshot.
func (r *ConnectionRegistry) GetServiceStatus(_ context.Context, orgID, runnerID, taskID string) (domain.ServiceStatus, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	st, ok := r.serviceStatus(orgID, runnerID, taskID)
	return st, ok, nil
}

// serviceStatus prunes the snapshots of connections that are gone and
// combines the rest: instance counts and instances add up, the state is the daemons' common
// one, else fatal when any is fatal, else degraded. Caller holds the mutex.
func (r *ConnectionRegistry) serviceStatus(orgID, runnerID, taskID string) (domain.ServiceStatus, bool) {
	k := svcKey(orgID, runnerID, taskID)
	recs := r.svcStatus[k]
	for d, rec := range recs {
		if r.record(orgID, runnerID, rec.connID) == nil {
			delete(recs, d)
		}
	}
	if len(recs) == 0 {
		delete(r.svcStatus, k)
		return domain.ServiceStatus{}, false
	}
	keys := make([]string, 0, len(recs))
	for d := range recs {
		keys = append(keys, d)
	}
	slices.Sort(keys)
	labels := r.daemonLabels(orgID, runnerID, keys, recs)

	var out domain.ServiceStatus
	for i, d := range keys {
		rec := recs[d]
		st := rec.status
		if i == 0 {
			out.TaskID, out.State = st.TaskID, st.State
		} else if st.State != out.State {
			out.State = domain.ServiceStateDegraded
		}
		out.DesiredInstances += st.DesiredInstances
		out.RunningInstances += st.RunningInstances
		if st.ReportedAt.After(out.ReportedAt) {
			out.ReportedAt = st.ReportedAt
		}
		for _, in := range st.Instances {
			if len(keys) > 1 {
				in.Daemon = labels[d]
			}
			out.Instances = append(out.Instances, in)
		}
		out.Daemons = append(out.Daemons, domain.ServiceDaemonState{Daemon: d, State: st.State})
	}
	if slices.ContainsFunc(out.Daemons, func(d domain.ServiceDaemonState) bool { return d.State == domain.ServiceStateFatal }) {
		out.State = domain.ServiceStateFatal
	}
	return out, true
}

// daemonLabels names each reporting daemon (by key) for the dashboard: the
// hostname of its connection's latest system snapshot, else the key itself
// (it hasn't pinged yet, or is gone). Daemons that would read the same (two
// on one host) get the last 6 characters of their key added so they stay
// apart. Caller holds the mutex.
func (r *ConnectionRegistry) daemonLabels(orgID, runnerID string, keys []string, recs map[string]svcRecord) map[string]string {
	labels := make(map[string]string, len(keys))
	seen := map[string]int{}
	for _, key := range keys {
		label := key
		if c := r.record(orgID, runnerID, recs[key].connID); c != nil && c.stats != nil && c.stats.Host != "" {
			label = c.stats.Host
		}
		labels[key] = label
		seen[label]++
	}
	for key, label := range labels {
		if seen[label] > 1 && label != key {
			labels[key] = label + " (" + key[max(0, len(key)-6):] + ")"
		}
	}
	return labels
}

// dropServiceStatus forgets the snapshots connectionID reported. Reads prune a
// gone connection's snapshots too, but only of a service someone reads: a
// daemon could otherwise leave snapshots of made-up services behind on every
// connection. Caller holds the mutex.
func (r *ConnectionRegistry) dropServiceStatus(orgID, runnerID, connectionID string) {
	prefix := svcKey(orgID, runnerID, "")
	for k, recs := range r.svcStatus {
		if !strings.HasPrefix(k, prefix) {
			continue
		}
		for d, rec := range recs {
			if rec.connID == connectionID {
				delete(recs, d)
			}
		}
		if len(recs) == 0 {
			delete(r.svcStatus, k)
		}
	}
}

func svcKey(orgID, runnerID, taskID string) string {
	return strings.Join([]string{orgID, runnerID, taskID}, "|")
}
