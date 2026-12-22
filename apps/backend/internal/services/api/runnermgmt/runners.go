package runnermgmt

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"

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
	// Env replaces the runner's variables (an empty map removes them all).
	Env *map[string]string
	// Secrets patches the runner's secrets (domain.SealSecretPatch).
	Secrets map[string]*domain.SecretInput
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
	if in.Env != nil {
		if err := domain.CheckEnvKeys(*in.Env); err != nil {
			return domain.Runner{}, fmt.Errorf("%w: %w", ErrInvalidEnv, err)
		}
		if err := domain.CheckEnvSize(*in.Env); err != nil {
			return domain.Runner{}, fmt.Errorf("%w: %w", ErrInvalidEnv, err)
		}
	}
	// Sealed once, before the transaction, so a retry reuses the values.
	var seal func(string) (string, error)
	if s.secrets.Enabled() {
		seal = s.secrets.Seal
	}
	sealed, err := domain.SealSecretPatch(in.Secrets, seal)
	if err != nil {
		return domain.Runner{}, fmt.Errorf("%w: %w", ErrInvalidEnv, err)
	}
	now := s.clock.Now().UTC()
	var (
		updated    domain.Runner
		wake       bool
		envChanged bool
		secrets    map[string]any
	)
	if err := s.withRepo(ctx, orgID, func(repo Repo) error {
		envChanged, secrets = false, nil
		existing, err := repo.GetRunnerByID(ctx, runnerID)
		if err != nil {
			return core.NotFoundAs(err, ErrRunnerNotFound)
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
		if in.Env != nil {
			envChanged = !maps.Equal(existing.Env, *in.Env)
			existing.Env = nil // none is NULL, not {}
			if len(*in.Env) > 0 {
				existing.Env = *in.Env
			}
		}
		if sealed != nil {
			secrets = domain.SecretAudit(existing.Secrets, sealed)
			existing.Secrets = domain.ApplySecretPatch(existing.Secrets, sealed)
		}
		if err := domain.CheckVars(existing.Env, existing.Secrets); err != nil {
			return fmt.Errorf("%w: %w", ErrInvalidEnv, err)
		}
		existing.UpdatedAt = now
		out, err := repo.UpdateRunner(ctx, existing)
		if err != nil {
			return core.NotFoundAs(err, ErrRunnerNotFound)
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
		if errors.Is(err, ErrRunnerNotFound) || errors.Is(err, ErrInvalidEnv) {
			return domain.Runner{}, err
		}
		return domain.Runner{}, fmt.Errorf("runnermgmt: update runner: %w", err)
	}
	if wake && s.wake != nil {
		// Best-effort: on failure the rows still dispatch on the fallback.
		_ = s.wake.Bump(ctx, orgID, now.UnixMilli())
	}
	var details map[string]any
	if envChanged || secrets != nil {
		// The names only: a value may be a secret.
		details = map[string]any{}
		if envChanged {
			details["envKeys"] = slices.Sorted(maps.Keys(updated.Env))
		}
		if secrets != nil {
			details["secrets"] = secrets
		}
		if s.publisher != nil {
			ev := msg.RunnerEnvChangedEvent{OrgID: orgID, RunnerID: runnerID}
			// Best-effort: a lost event leaves the services on their old env
			// until the runner's next reconnect re-applies them.
			if err := s.publisher.Publish(ctx, msg.TopicRunnerEnvChanged(orgID, runnerID), ev); err != nil {
				slog.Warn("runnermgmt: publish env change failed", "err", err, "orgId", orgID, "runnerId", runnerID)
			}
		}
	}
	s.recordRunner(ctx, orgID, "runner.update", runnerID, details)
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
			return core.NotFoundAs(err, ErrRunnerNotFound)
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
	// An expired token tried since the runner was last seen says why it is
	// still offline; an older one is history.
	if s.authCache != nil {
		if at, ok := s.authCache.ExpiredTokenAt(orgID, runnerID); ok && (found.LastSeenAt == nil || at.After(*found.LastSeenAt)) {
			found.ExpiredTokenAt = &at
		}
	}
	return found, nil
}

// ListRunners reads one page of the org's runners; total is set on the first
// page only.
func (s *Service) ListRunners(ctx context.Context, orgID string, f domain.RunnerListFilter) (runners []domain.Runner, more bool, total *int, err error) {
	if f.Status != "" {
		if f.Online, err = s.onlineRunners(ctx, orgID); err != nil {
			return nil, false, nil, err
		}
	}
	err = s.withRepo(ctx, orgID, func(repo Repo) error {
		var err error
		runners, more, total, err = pagecursor.Read(f.Limit, f.After == "",
			func(limit int) ([]domain.Runner, error) {
				f := f
				f.Limit = limit
				return repo.ListRunnerPage(ctx, f)
			},
			func(limit int) (int, error) { return repo.CountRunners(ctx, f, limit) })
		if err != nil {
			return err
		}
		return s.withTokenExpiry(ctx, repo, runners)
	})
	if err != nil {
		return nil, false, nil, fmt.Errorf("runnermgmt: list runners: %w", err)
	}
	return runners, more, total, nil
}

// onlineRunners lists the org's runners holding a live connection.
func (s *Service) onlineRunners(ctx context.Context, orgID string) ([]string, error) {
	if s.fleet == nil {
		return nil, nil
	}
	ids, err := s.fleet.OnlineRunners(ctx, orgID)
	if err != nil {
		return nil, fmt.Errorf("runnermgmt: online runners: %w", err)
	}
	return ids, nil
}

// TaskCounts sums up the runner's tasks for its page.
func (s *Service) TaskCounts(ctx context.Context, orgID, runnerID string) (domain.RunnerTaskCounts, error) {
	var out domain.RunnerTaskCounts
	if err := s.withRepo(ctx, orgID, func(repo Repo) error {
		var err error
		out, err = repo.RunnerTaskCounts(ctx, runnerID)
		return err
	}); err != nil {
		return out, fmt.Errorf("runnermgmt: task counts: %w", err)
	}
	if s.fleet != nil {
		n, err := s.fleet.RunningServices(ctx, orgID, runnerID)
		if err != nil {
			return out, fmt.Errorf("runnermgmt: running services: %w", err)
		}
		out.RunningServices = n
	}
	return out, nil
}

// withTokenExpiry sets each runner's TokenExpiresAt in place.
func (s *Service) withTokenExpiry(ctx context.Context, repo Repo, runners []domain.Runner) error {
	ids := make([]string, len(runners))
	for i, r := range runners {
		ids[i] = r.ID
	}
	expiries, err := repo.ListRunnerTokenExpiries(ctx, ids, s.clock.Now())
	if err != nil {
		return err
	}
	for i := range runners {
		if at, ok := expiries[runners[i].ID]; ok {
			runners[i].TokenExpiresAt = &at
		}
	}
	return nil
}

// DeleteRunner removes a runner. FK cascades take down tokens, tasks,
// schedules, triggers, executions, and runner_connections rows. The runner's
// token hashes are collected first so their positive-auth cache entries can be
// purged after deletion, otherwise a cached decision would let the runner
// keep reconnecting until the cache TTL elapsed. Its executions' archives are
// deleted first, since the cascade drops the only record of them: a failed
// archive delete keeps the runner, so a retry can finish the job.
func (s *Service) DeleteRunner(ctx context.Context, orgID, runnerID string) error {
	var tokenHashes []string
	if err := s.withRepo(ctx, orgID, func(repo Repo) error {
		if _, err := repo.GetRunnerByID(ctx, runnerID); err != nil {
			return core.NotFoundAs(err, ErrRunnerNotFound)
		}
		// Best-effort: a listing error doesn't block deletion: those cache
		// entries then age out via TTL.
		if tokens, err := repo.ListRunnerTokensByRunnerID(ctx, runnerID); err == nil {
			tokenHashes = make([]string, 0, len(tokens))
			for _, t := range tokens {
				tokenHashes = append(tokenHashes, t.Hash)
			}
		}
		paths, err := repo.ListLogPathsByRunner(ctx, runnerID)
		if err != nil {
			return fmt.Errorf("list log paths: %w", err)
		}
		if err := s.deleteArchives(ctx, orgID, paths); err != nil {
			return err
		}
		return repo.DeleteRunner(ctx, runnerID)
	}); err != nil {
		if errors.Is(err, ErrRunnerNotFound) {
			return err
		}
		return fmt.Errorf("runnermgmt: delete runner: %w", err)
	}
	s.invalidateAuthCache(ctx, tokenHashes...)
	s.disconnect(ctx, orgID, runnerID, "", msg.DisconnectReasonRunnerDeleted)
	// Per token too: the hub then also refuses a socket of this runner that
	// is still mid-handshake (wsserver.Server.add).
	for _, h := range tokenHashes {
		s.disconnect(ctx, orgID, runnerID, h, msg.DisconnectReasonRunnerDeleted)
	}
	s.recordRunner(ctx, orgID, "runner.delete", runnerID, nil)
	return nil
}

// disconnect asks the hub to close the runner's sockets that used tokenHash
// (all of them when empty). Best-effort: the auth cache is already purged, so
// a lost command only delays the drop until the daemon next reconnects.
func (s *Service) disconnect(ctx context.Context, orgID, runnerID, tokenHash, reason string) {
	if s.publisher == nil {
		return
	}
	_ = s.publisher.Publish(ctx, msg.TopicRunnerDisconnect(orgID, runnerID), msg.RunnerDisconnectCmd{
		OrgID: orgID, RunnerID: runnerID, TokenHash: tokenHash, Reason: reason,
	})
}

// requireRunnerExists is a small helper used by sub-resource handlers (tokens,
// connections, executions) so they 404 cleanly on a missing runner.
func requireRunnerExists(ctx context.Context, repo Repo, runnerID string) error {
	if _, err := repo.GetRunnerByID(ctx, runnerID); err != nil {
		return core.NotFoundAs(err, ErrRunnerNotFound)
	}
	return nil
}
