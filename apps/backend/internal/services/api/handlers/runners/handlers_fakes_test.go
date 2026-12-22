package runnershandlers_test

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/testutil/orgfake"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/wire"
	"github.com/runwisp/station-backend/internal/services/api/runnermgmt"
)

type fakeRepo struct{ *orgfake.RunnerRepo }

func (r *fakeRepo) InsertRunner(_ context.Context, runner domain.Runner) (domain.Runner, error) {
	r.Lock()
	defer r.Unlock()
	if _, ok := r.Runners[runner.ID]; ok {
		return domain.Runner{}, runnermgmt.ErrRunnerAlreadyExists
	}
	r.Runners[runner.ID] = runner
	return runner, nil
}

type fakeRepoFor struct {
	*orgfake.ByOrg[*orgfake.RunnerRepo]
}

func newFakeRepoFor() *fakeRepoFor { return &fakeRepoFor{orgfake.NewByOrg(orgfake.NewRunnerRepo)} }

func (f *fakeRepoFor) Open(_ context.Context, orgID string) (runnermgmt.Repo, func(), error) {
	return &fakeRepo{f.Get(orgID)}, func() {}, nil
}

// fakeLiveRegistry stands in for the in-memory live registry. Keyed by
// "orgID/runnerID" so a test can seed live connections for a specific runner.
type fakeLiveRegistry struct {
	mu    sync.Mutex
	conns map[string][]domain.RunnerConnection
	stats map[string][]domain.SystemStats
}

func newFakeLiveRegistry() *fakeLiveRegistry {
	return &fakeLiveRegistry{
		conns: map[string][]domain.RunnerConnection{},
		stats: map[string][]domain.SystemStats{},
	}
}

func (r *fakeLiveRegistry) putStats(orgID, runnerID string, s ...domain.SystemStats) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stats[orgID+"/"+runnerID] = s
}

func (r *fakeLiveRegistry) ListSystemStats(_ context.Context, orgID, runnerID string) ([]domain.SystemStats, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stats[orgID+"/"+runnerID], nil
}

func (r *fakeLiveRegistry) put(orgID, runnerID string, c domain.RunnerConnection) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := orgID + "/" + runnerID
	r.conns[key] = append(r.conns[key], c)
}

func (r *fakeLiveRegistry) ListForOrg(_ context.Context, orgID, runnerID string) ([]domain.RunnerConnection, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]domain.RunnerConnection(nil), r.conns[orgID+"/"+runnerID]...), nil
}

// fakeDaemons stands in for Hub on req.runner.agent: it records each request
// and answers with reply.
type fakeDaemons struct {
	mu    sync.Mutex
	reqs  []msg.RunnerAgentRequest
	reply msg.DaemonResultsReply
}

func (d *fakeDaemons) Request(_ context.Context, topic string, data []byte, _ time.Duration) ([]byte, error) {
	if topic != msg.TopicReqRunnerAgent {
		return nil, fmt.Errorf("unexpected topic %q", topic)
	}
	var req msg.RunnerAgentRequest
	if err := wire.Decode(data, &req); err != nil {
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.reqs = append(d.reqs, req)
	return wire.Encode(d.reply)
}
