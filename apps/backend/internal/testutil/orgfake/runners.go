package orgfake

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/testutil"
)

// RunnerRepo is runnermgmt.Repo over one org's rows, less InsertRunner. A test
// touching a field directly holds the lock.
type RunnerRepo struct {
	sync.Mutex
	Runners     map[string]domain.Runner
	Tokens      map[string]domain.RunnerToken        // by hash
	Connections map[string][]domain.RunnerConnection // by runner
	Executions  map[string][]domain.Execution        // by runner
	Rewound     []string                             // RewindQueuedByRunner runner ids
}

// NewRunnerRepo returns an empty RunnerRepo.
func NewRunnerRepo() *RunnerRepo {
	return &RunnerRepo{
		Runners:     map[string]domain.Runner{},
		Tokens:      map[string]domain.RunnerToken{},
		Connections: map[string][]domain.RunnerConnection{},
		Executions:  map[string][]domain.Execution{},
	}
}

func (r *RunnerRepo) RewindQueuedByRunner(_ context.Context, runnerID string, _ time.Time) error {
	r.Lock()
	defer r.Unlock()
	r.Rewound = append(r.Rewound, runnerID)
	return nil
}

func (r *RunnerRepo) UpdateRunner(_ context.Context, runner domain.Runner) (domain.Runner, error) {
	r.Lock()
	defer r.Unlock()
	if _, ok := r.Runners[runner.ID]; !ok {
		return domain.Runner{}, core.ErrNotFound
	}
	r.Runners[runner.ID] = runner
	return runner, nil
}

func (r *RunnerRepo) GetRunnerByID(_ context.Context, id string) (domain.Runner, error) {
	r.Lock()
	defer r.Unlock()
	v, ok := r.Runners[id]
	if !ok {
		return domain.Runner{}, core.ErrNotFound
	}
	return v, nil
}

func (r *RunnerRepo) matchRunners(f domain.RunnerListFilter) []domain.Runner {
	r.Lock()
	defer r.Unlock()
	out := make([]domain.Runner, 0, len(r.Runners))
	for _, v := range r.Runners {
		if v.ID > f.After && strings.Contains(strings.ToLower(v.ID), strings.ToLower(f.Q)) &&
			(f.Status != domain.RunnerStatusDisabled || !v.Enabled) {
			out = append(out, v)
		}
	}
	slices.SortFunc(out, func(a, b domain.Runner) int { return strings.Compare(a.ID, b.ID) })
	return out
}

func (r *RunnerRepo) ListRunnerPage(_ context.Context, f domain.RunnerListFilter) ([]domain.Runner, error) {
	out := r.matchRunners(f)
	return out[:min(len(out), f.Limit)], nil
}

func (r *RunnerRepo) CountRunners(_ context.Context, f domain.RunnerListFilter, limit int) (int, error) {
	f.After = ""
	return min(len(r.matchRunners(f)), limit), nil
}

func (r *RunnerRepo) RunnerTaskCounts(context.Context, string) (domain.RunnerTaskCounts, error) {
	return domain.RunnerTaskCounts{}, nil
}

func (r *RunnerRepo) DeleteRunner(_ context.Context, id string) error {
	r.Lock()
	defer r.Unlock()
	delete(r.Runners, id)
	for h, t := range r.Tokens {
		if t.RunnerID == id {
			delete(r.Tokens, h)
		}
	}
	delete(r.Connections, id)
	delete(r.Executions, id)
	return nil
}

func (r *RunnerRepo) InsertRunnerToken(_ context.Context, t domain.RunnerToken) (domain.RunnerToken, error) {
	r.Lock()
	defer r.Unlock()
	r.Tokens[t.Hash] = t
	return t, nil
}

func (r *RunnerRepo) ListRunnerTokenExpiries(_ context.Context, _ []string, now time.Time) (map[string]time.Time, error) {
	r.Lock()
	defer r.Unlock()
	out := map[string]time.Time{}
	for _, t := range r.Tokens {
		if at, ok := out[t.RunnerID]; t.ExpiresAt.After(now) && (!ok || t.ExpiresAt.Before(at)) {
			out[t.RunnerID] = t.ExpiresAt
		}
	}
	return out, nil
}

func (r *RunnerRepo) ListRunnerTokensByRunnerID(_ context.Context, runnerID string) ([]domain.RunnerToken, error) {
	r.Lock()
	defer r.Unlock()
	out := []domain.RunnerToken{}
	for _, t := range r.Tokens {
		if t.RunnerID == runnerID {
			out = append(out, t)
		}
	}
	return out, nil
}

func (r *RunnerRepo) DeleteRunnerToken(_ context.Context, runnerID, hash string) error {
	r.Lock()
	defer r.Unlock()
	t, ok := r.Tokens[hash]
	if !ok || t.RunnerID != runnerID {
		return core.ErrNotFound
	}
	delete(r.Tokens, hash)
	return nil
}

func (r *RunnerRepo) ListRunnerConnectionsByRunnerID(_ context.Context, runnerID string) ([]domain.RunnerConnection, error) {
	r.Lock()
	defer r.Unlock()
	out := append([]domain.RunnerConnection(nil), r.Connections[runnerID]...)
	return out, nil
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

func (r *RunnerRepo) ListRunnerTokenPage(ctx context.Context, runnerID string, after *domain.RunnerPageKey, limit int) ([]domain.RunnerToken, error) {
	all, _ := r.ListRunnerTokensByRunnerID(ctx, runnerID)
	return newestFirst(all, tokenKey, after, limit), nil
}

func (r *RunnerRepo) CountRunnerTokens(ctx context.Context, runnerID string, liveAt time.Time, limit int) (int, error) {
	all, _ := r.ListRunnerTokensByRunnerID(ctx, runnerID)
	n := 0
	for _, t := range all {
		if t.ExpiresAt.After(liveAt) {
			n++
		}
	}
	return min(n, limit), nil
}

func (r *RunnerRepo) DeleteOtherRunnerTokens(_ context.Context, runnerID, keep string) ([]domain.RunnerToken, error) {
	r.Lock()
	defer r.Unlock()
	var out []domain.RunnerToken
	for h, t := range r.Tokens {
		if t.RunnerID == runnerID && h != keep {
			out = append(out, t)
			delete(r.Tokens, h)
		}
	}
	return out, nil
}

func (r *RunnerRepo) openConns(runnerID string, openOnly bool) []domain.RunnerConnection {
	r.Lock()
	defer r.Unlock()
	var out []domain.RunnerConnection
	for _, c := range r.Connections[runnerID] {
		if !openOnly || c.DisconnectedAt == nil {
			out = append(out, c)
		}
	}
	return out
}

func (r *RunnerRepo) ListRunnerConnectionPage(_ context.Context, runnerID string, openOnly bool, after *domain.RunnerPageKey, limit int) ([]domain.RunnerConnection, error) {
	return newestFirst(r.openConns(runnerID, openOnly), connKey, after, limit), nil
}

func (r *RunnerRepo) CountRunnerConnections(_ context.Context, runnerID string, openOnly bool, limit int) (int, error) {
	return min(len(r.openConns(runnerID, openOnly)), limit), nil
}

func (r *RunnerRepo) CountActiveByConnection(_ context.Context, _ string) (map[string]int, error) {
	return map[string]int{}, nil
}

func (r *RunnerRepo) MarkRunnerConnectionDisconnected(_ context.Context, connectionID string, at time.Time, _ string) error {
	r.Lock()
	defer r.Unlock()
	for runnerID, conns := range r.Connections {
		for i := range conns {
			if conns[i].ID == connectionID {
				stamp := at
				r.Connections[runnerID][i].DisconnectedAt = &stamp
				return nil
			}
		}
	}
	return core.ErrNotFound
}

func (r *RunnerRepo) CountExecutionsFiltered(_ context.Context, f domain.ExecutionListFilter, limit int) (int, error) {
	r.Lock()
	defer r.Unlock()
	return min(len(r.Executions[f.RunnerID]), limit), nil
}

func (r *RunnerRepo) ListExecutionsByRunnerID(_ context.Context, runnerID string, f domain.ExecutionListFilter) ([]domain.Execution, error) {
	r.Lock()
	defer r.Unlock()
	return testutil.PageExecutions(r.Executions[runnerID], f), nil
}

func (r *RunnerRepo) ListLogPathsByRunner(context.Context, string) ([]string, error) { return nil, nil }

func (r *RunnerRepo) DeleteExpiredRunnerTokens(_ context.Context, runnerID string, now time.Time) error {
	r.Lock()
	defer r.Unlock()
	for h, t := range r.Tokens {
		if t.RunnerID == runnerID && !t.ExpiresAt.After(now) {
			delete(r.Tokens, h)
		}
	}
	return nil
}
