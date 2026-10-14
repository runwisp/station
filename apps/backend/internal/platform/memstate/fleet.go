package memstate

import (
	"context"
	"strings"
)

// OnlineRunners lists the org's runners holding a live connection right now.
// It walks every runner key in the registry: memory only, no database.
func (r *ConnectionRegistry) OnlineRunners(_ context.Context, orgID string) ([]string, error) {
	prefix := runnerKey(orgID, "")
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	var out []string
	for k, m := range r.conns {
		if !strings.HasPrefix(k, prefix) {
			continue
		}
		for _, rec := range m {
			if !now.After(rec.expiresAt) {
				out = append(out, rec.conn.RunnerID)
				break
			}
		}
	}
	return out, nil
}

// RunningServices counts the runner's services with an instance up, from the
// live snapshots its daemons report.
func (r *ConnectionRegistry) RunningServices(_ context.Context, orgID, runnerID string) (int, error) {
	prefix := svcKey(orgID, runnerID, "")
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for k := range r.svcStatus {
		if !strings.HasPrefix(k, prefix) {
			continue
		}
		// serviceStatus may delete k; deleting while ranging is safe in Go.
		if st, ok := r.serviceStatus(orgID, runnerID, strings.TrimPrefix(k, prefix)); ok && st.RunningInstances > 0 {
			n++
		}
	}
	return n, nil
}
