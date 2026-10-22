package runnermgmt

import (
	"context"
	"errors"
	"fmt"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/pagecursor"
)

// CreateRunnerInput is the user-facing payload for CreateRunner.
type CreateRunnerInput struct {
	ID               string
	ConcurrencyLimit *int
	Enabled          *bool
}

// UpdateRunnerInput captures the patch for UpdateRunner. Nil fields leave the
// existing value alone. The ID is immutable.
type UpdateRunnerInput struct {
	Enabled          *bool
	ConcurrencyLimit *int
	// ClearConcurrencyLimit removes the limit; it wins over ConcurrencyLimit.
	ClearConcurrencyLimit bool
}

// CreateRunner inserts a new runner row.
func (s *Service) CreateRunner(ctx context.Context, orgID string, in CreateRunnerInput) (domain.Runner, error) {
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	now := s.clock.Now().UTC()
	runner := domain.Runner{
		ID:               in.ID,
		Enabled:          enabled,
		ConcurrencyLimit: in.ConcurrencyLimit,
		TaskNames:        []string{},
		UpdatedAt:        now,
	}
	var created domain.Runner
	if err := s.withRepo(ctx, orgID, func(repo Repo) error {
		if n, err := repo.CountRunners(ctx, domain.RunnerListFilter{}, maxOrgRunners); err != nil {
			return err
		} else if n >= maxOrgRunners {
			return ErrRunnerLimit
		}
		out, err := repo.InsertRunner(ctx, runner)
		if errors.Is(err, core.ErrConflict) {
			return ErrRunnerAlreadyExists
		}
		if err != nil {
			return err
		}
		created = out
		return nil
	}); err != nil {
		return domain.Runner{}, fmt.Errorf("runnermgmt: create runner: %w", err)
	}
	s.recordRunner(ctx, orgID, "runner.create", created.ID, nil)
	return created, nil
}

// UpdateRunner patches mutable fields on an existing runner row.
func (s *Service) UpdateRunner(ctx context.Context, orgID, runnerID string, in UpdateRunnerInput) (domain.Runner, error) {
	now := s.clock.Now().UTC()
	var (
		updated domain.Runner
		wake    bool
	)
	if err := s.withRepo(ctx, orgID, func(repo Repo) error {
		existing, err := repo.GetRunnerByID(ctx, runnerID)
		if err != nil {
			return mapRunnerNotFound(err)
		}
		before := existing
		if in.Enabled != nil {
			existing.Enabled = *in.Enabled
		}
		if in.ConcurrencyLimit != nil {
			v := *in.ConcurrencyLimit
			existing.ConcurrencyLimit = &v
		}
		if in.ClearConcurrencyLimit {
			existing.ConcurrencyLimit = nil
		}
		existing.UpdatedAt = now
		out, err := repo.UpdateRunner(ctx, existing)
		if err != nil {
			return mapRunnerNotFound(err)
		}
		updated = out
		if concurrencyChanged(before, out) {
			// Queued executions sit out the scheduler's queue fallback; hand
			// them a fresh decision under the new limit now.
			if err := repo.RewindQueuedByRunner(ctx, runnerID, now); err != nil {
				return fmt.Errorf("rewind queued: %w", err)
			}
			wake = true
		}
		// A disabled runner is paused: its pending runs waited, so enabling it
		// hands them to the scheduler now.
		if out.Enabled && !before.Enabled {
			wake = true
		}
		return nil
	}); err != nil {
		if errors.Is(err, ErrRunnerNotFound) {
			return domain.Runner{}, err
		}
		return domain.Runner{}, fmt.Errorf("runnermgmt: update runner: %w", err)
	}
	if wake && s.wake != nil {
		// Best-effort: on failure the rows still dispatch on the fallback.
		_ = s.wake.Bump(ctx, orgID, now.UnixMilli())
	}
	s.recordRunner(ctx, orgID, "runner.update", runnerID, nil)
	return updated, nil
}

// concurrencyChanged reports whether a runner edit changed its shared
// concurrency ceiling.
func concurrencyChanged(before, after domain.Runner) bool {
	return (before.ConcurrencyLimit == nil) != (after.ConcurrencyLimit == nil) ||
		(before.ConcurrencyLimit != nil && *before.ConcurrencyLimit != *after.ConcurrencyLimit)
}

// GetRunner reads a runner by ID.
func (s *Service) GetRunner(ctx context.Context, orgID, runnerID string) (domain.Runner, error) {
	var found domain.Runner
	if err := s.withRepo(ctx, orgID, func(repo Repo) error {
		out, err := repo.GetRunnerByID(ctx, runnerID)
		if err != nil {
			return mapRunnerNotFound(err)
		}
		runners := []domain.Runner{out}
		if err := s.withTokenExpiry(ctx, repo, runners); err != nil {
			return err
		}
		found = runners[0]
		return nil
	}); err != nil {
		if errors.Is(err, ErrRunnerNotFound) {
			return domain.Runner{}, err
		}
		return domain.Runner{}, fmt.Errorf("runnermgmt: get runner: %w", err)
	}
	return found, nil
}

