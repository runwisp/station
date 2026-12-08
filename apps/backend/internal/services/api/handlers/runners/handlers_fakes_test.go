package runnershandlers_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/testutil"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/wire"
	"github.com/runwisp/station-backend/internal/services/api/runnermgmt"
)

// fakeStore mirrors the per-org backing store used by the runnermgmt service
// tests. Kept inline so the harness in this file is self-contained.
type fakeStore struct {
	mu          sync.Mutex
	runners     map[string]domain.Runner
	tokens      map[string]domain.RunnerToken
	connections map[string][]domain.RunnerConnection
	executions  map[string][]domain.Execution
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		runners:     map[string]domain.Runner{},
		tokens:      map[string]domain.RunnerToken{},
		connections: map[string][]domain.RunnerConnection{},
		executions:  map[string][]domain.Execution{},
	}
}

type fakeRepo struct{ s *fakeStore }

func (r *fakeRepo) InsertRunner(_ context.Context, runner domain.Runner) (domain.Runner, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	if _, ok := r.s.runners[runner.ID]; ok {
		return domain.Runner{}, runnermgmt.ErrRunnerAlreadyExists
	}
	r.s.runners[runner.ID] = runner
	return runner, nil
}

func (r *fakeRepo) RewindQueuedByRunner(context.Context, string, time.Time) error { return nil }

func (r *fakeRepo) UpdateRunner(_ context.Context, runner domain.Runner) (domain.Runner, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	if _, ok := r.s.runners[runner.ID]; !ok {
		return domain.Runner{}, core.ErrNotFound
	}
	r.s.runners[runner.ID] = runner
	return runner, nil
}

func (r *fakeRepo) GetRunnerByID(_ context.Context, id string) (domain.Runner, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	v, ok := r.s.runners[id]
	if !ok {
		return domain.Runner{}, core.ErrNotFound
	}
	return v, nil
}

func (r *fakeRepo) matchRunners(f domain.RunnerListFilter) []domain.Runner {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	out := make([]domain.Runner, 0, len(r.s.runners))
	for _, v := range r.s.runners {
		if v.ID > f.After && strings.Contains(strings.ToLower(v.ID), strings.ToLower(f.Q)) &&
			(f.Status != domain.RunnerStatusDisabled || !v.Enabled) {
			out = append(out, v)
		}
	}
	slices.SortFunc(out, func(a, b domain.Runner) int { return strings.Compare(a.ID, b.ID) })
	return out
}

func (r *fakeRepo) ListRunnerPage(_ context.Context, f domain.RunnerListFilter) ([]domain.Runner, error) {
	out := r.matchRunners(f)
	return out[:min(len(out), f.Limit)], nil
}

func (r *fakeRepo) CountRunners(_ context.Context, f domain.RunnerListFilter, limit int) (int, error) {
	f.After = ""
	return min(len(r.matchRunners(f)), limit), nil
}

func (r *fakeRepo) RunnerTaskCounts(context.Context, string) (domain.RunnerTaskCounts, error) {
	return domain.RunnerTaskCounts{}, nil
}

func (r *fakeRepo) DeleteRunner(_ context.Context, id string) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	delete(r.s.runners, id)
	for h, t := range r.s.tokens {
		if t.RunnerID == id {
			delete(r.s.tokens, h)
		}
	}
	delete(r.s.connections, id)
	delete(r.s.executions, id)
	return nil
}

func (r *fakeRepo) InsertRunnerToken(_ context.Context, t domain.RunnerToken) (domain.RunnerToken, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	r.s.tokens[t.Hash] = t
	return t, nil
}

func (r *fakeRepo) ListRunnerTokenExpiries(_ context.Context, _ []string, now time.Time) (map[string]time.Time, error) {
	out := map[string]time.Time{}
	for _, t := range r.s.tokens {
		if at, ok := out[t.RunnerID]; t.ExpiresAt.After(now) && (!ok || t.ExpiresAt.Before(at)) {
			out[t.RunnerID] = t.ExpiresAt
		}
	}
	return out, nil
}

func (r *fakeRepo) ListRunnerTokensByRunnerID(_ context.Context, runnerID string) ([]domain.RunnerToken, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	out := []domain.RunnerToken{}
	for _, t := range r.s.tokens {
		if t.RunnerID == runnerID {
			out = append(out, t)
		}
	}
	return out, nil
}

func (r *fakeRepo) DeleteRunnerToken(_ context.Context, runnerID, hash string) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	t, ok := r.s.tokens[hash]
	if !ok || t.RunnerID != runnerID {
		return core.ErrNotFound
	}
	delete(r.s.tokens, hash)
	return nil
}

func (r *fakeRepo) ListRunnerConnectionsByRunnerID(_ context.Context, runnerID string) ([]domain.RunnerConnection, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	return append([]domain.RunnerConnection(nil), r.s.connections[runnerID]...), nil
}

// newestFirst orders rows by (at, id) descending and keeps those after the key.
func newestFirst[T any](rows []T, key func(T) domain.RunnerPageKey, after *domain.RunnerPageKey, limit int) []T {
	slices.SortFunc(rows, func(a, b T) int {
		ka, kb := key(a), key(b)
		if c := kb.At.Compare(ka.At); c != 0 {
			return c
		}
		return strings.Compare(kb.ID, ka.ID)
	})
	out := rows[:0:0]
	for _, row := range rows {
		k := key(row)
		if after == nil || k.At.Before(after.At) || (k.At.Equal(after.At) && k.ID < after.ID) {
			out = append(out, row)
		}
	}
	return out[:min(len(out), limit)]
}

func tokenKey(t domain.RunnerToken) domain.RunnerPageKey {
	return domain.RunnerPageKey{At: t.CreatedAt, ID: t.Hash}
}

func connKey(c domain.RunnerConnection) domain.RunnerPageKey {
	return domain.RunnerPageKey{At: c.ConnectedAt, ID: c.ID}
}

func (r *fakeRepo) ListRunnerTokenPage(ctx context.Context, runnerID string, after *domain.RunnerPageKey, limit int) ([]domain.RunnerToken, error) {
	all, _ := r.ListRunnerTokensByRunnerID(ctx, runnerID)
	return newestFirst(all, tokenKey, after, limit), nil
}

func (r *fakeRepo) CountRunnerTokens(ctx context.Context, runnerID string, liveAt time.Time, limit int) (int, error) {
	all, _ := r.ListRunnerTokensByRunnerID(ctx, runnerID)
	n := 0
	for _, t := range all {
		if t.ExpiresAt.After(liveAt) {
			n++
		}
	}
	return min(n, limit), nil
}

func (r *fakeRepo) DeleteOtherRunnerTokens(_ context.Context, runnerID, keep string) ([]domain.RunnerToken, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	var out []domain.RunnerToken
	for h, t := range r.s.tokens {
		if t.RunnerID == runnerID && h != keep {
			out = append(out, t)
			delete(r.s.tokens, h)
		}
	}
	return out, nil
}

func (r *fakeRepo) openConns(runnerID string, openOnly bool) []domain.RunnerConnection {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	var out []domain.RunnerConnection
	for _, c := range r.s.connections[runnerID] {
		if !openOnly || c.DisconnectedAt == nil {
			out = append(out, c)
		}
	}
	return out
}

func (r *fakeRepo) ListRunnerConnectionPage(_ context.Context, runnerID string, openOnly bool, after *domain.RunnerPageKey, limit int) ([]domain.RunnerConnection, error) {
	return newestFirst(r.openConns(runnerID, openOnly), connKey, after, limit), nil
}

func (r *fakeRepo) CountRunnerConnections(_ context.Context, runnerID string, openOnly bool, limit int) (int, error) {
	return min(len(r.openConns(runnerID, openOnly)), limit), nil
}

func (r *fakeRepo) CountActiveByConnection(_ context.Context, _ string) (map[string]int, error) {
	return map[string]int{}, nil
}

func (r *fakeRepo) MarkRunnerConnectionDisconnected(_ context.Context, connectionID string, at time.Time, _ string) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	for runnerID, conns := range r.s.connections {
		for i := range conns {
			if conns[i].ID == connectionID {
				stamp := at
				r.s.connections[runnerID][i].DisconnectedAt = &stamp
				return nil
			}
		}
	}
	return core.ErrNotFound
}

func (r *fakeRepo) CountExecutionsFiltered(_ context.Context, f domain.ExecutionListFilter, limit int) (int, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	return min(len(r.s.executions[f.RunnerID]), limit), nil
}

func (r *fakeRepo) ListExecutionsByRunnerID(_ context.Context, runnerID string, f domain.ExecutionListFilter) ([]domain.Execution, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	return testutil.PageExecutions(r.s.executions[runnerID], f), nil
}

type fakeRepoFor struct {
	mu     sync.Mutex
	stores map[string]*fakeStore
}

func newFakeRepoFor() *fakeRepoFor { return &fakeRepoFor{stores: map[string]*fakeStore{}} }

func (f *fakeRepoFor) Open(_ context.Context, orgID string) (runnermgmt.Repo, func(), error) {
	f.mu.Lock()
	s, ok := f.stores[orgID]
	if !ok {
		s = newFakeStore()
		f.stores[orgID] = s
	}
	f.mu.Unlock()
	return &fakeRepo{s: s}, func() {}, nil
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

func (r *fakeRepo) ListLogPathsByRunner(context.Context, string) ([]string, error) { return nil, nil }

func (r *fakeRepo) DeleteExpiredRunnerTokens(_ context.Context, runnerID string, now time.Time) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	for h, t := range r.s.tokens {
		if t.RunnerID == runnerID && !t.ExpiresAt.After(now) {
			delete(r.s.tokens, h)
		}
	}
	return nil
}
