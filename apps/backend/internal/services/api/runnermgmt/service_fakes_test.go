package runnermgmt

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/testutil"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
)

// fakeStore is a per-org in-memory backing store. Tests share it across calls
// via fakeRepoFor so multiple service operations on the same orgID see the
// same data.
type fakeStore struct {
	mu          sync.Mutex
	runners     map[string]domain.Runner
	tokens      map[string]domain.RunnerToken // keyed by hash
	connections map[string][]domain.RunnerConnection
	executions  map[string][]domain.Execution
	rewound     []string // RewindQueuedByRunner runner ids
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		runners:     map[string]domain.Runner{},
		tokens:      map[string]domain.RunnerToken{},
		connections: map[string][]domain.RunnerConnection{},
		executions:  map[string][]domain.Execution{},
	}
}

// fakeRepo is a Repo bound to a single fakeStore.
type fakeRepo struct{ s *fakeStore }

func (r *fakeRepo) InsertRunner(_ context.Context, runner domain.Runner) (domain.Runner, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	if _, ok := r.s.runners[runner.ID]; ok {
		return domain.Runner{}, ErrRunnerAlreadyExists
	}
	r.s.runners[runner.ID] = runner
	return runner, nil
}

func (r *fakeRepo) RewindQueuedByRunner(_ context.Context, runnerID string, _ time.Time) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	r.s.rewound = append(r.s.rewound, runnerID)
	return nil
}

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

