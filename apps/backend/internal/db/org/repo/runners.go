package orgrepo

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	orgsqlc "github.com/runwisp/station-backend/internal/db/org/sqlc"
	"github.com/runwisp/station-backend/internal/domain"
)

// InsertRunner writes a new runner row. core.ErrConflict when the ID is taken.
func (r *Repo) InsertRunner(ctx context.Context, runner domain.Runner) (domain.Runner, error) {
	taskNamesJSON, err := sliceToJSONString(runner.TaskNames)
	if err != nil {
		return domain.Runner{}, fmt.Errorf("encode task_names: %w", err)
	}
	row, err := r.q.InsertRunner(ctx, orgsqlc.InsertRunnerParams{
		OrgID:            r.orgID,
		ID:               runner.ID,
		Enabled:          boolToInt64(runner.Enabled),
		ConcurrencyLimit: nullableIntToInt64(runner.ConcurrencyLimit),
		TaskNames:        taskNamesJSON,
		UpdatedAt:        timeToEpochMS(runner.UpdatedAt),
	})
	if err != nil {
		return domain.Runner{}, mapConflict(err)
	}
	return toDomainRunner(row)
}

// UpdateRunner overwrites every mutable column on a runner row.
func (r *Repo) UpdateRunner(ctx context.Context, runner domain.Runner) (domain.Runner, error) {
	taskNamesJSON, err := sliceToJSONString(runner.TaskNames)
	if err != nil {
		return domain.Runner{}, fmt.Errorf("encode task_names: %w", err)
	}
	row, err := r.q.UpdateRunner(ctx, orgsqlc.UpdateRunnerParams{
		OrgID:            r.orgID,
		Enabled:          boolToInt64(runner.Enabled),
		ConcurrencyLimit: nullableIntToInt64(runner.ConcurrencyLimit),
		TaskNames:        taskNamesJSON,
		UpdatedAt:        timeToEpochMS(runner.UpdatedAt),
		ID:               runner.ID,
	})
	if err != nil {
		return domain.Runner{}, mapNotFound(err)
	}
	out, err := toDomainRunner(row)
	// Not columns: carry the caller's connection-derived values through.
	out.StationDispatch, out.Capabilities, out.LastSeenAt = runner.StationDispatch, runner.Capabilities, runner.LastSeenAt
	return out, err
}

// GetRunnerByID fetches a runner by primary key.
func (r *Repo) GetRunnerByID(ctx context.Context, id string) (domain.Runner, error) {
	row, err := r.q.GetRunnerByID(ctx, orgsqlc.GetRunnerByIDParams{OrgID: r.orgID, ID: id})
	if err != nil {
		return domain.Runner{}, mapNotFound(err)
	}
	return withConnection(row.Runner, row.LastCapabilities, row.LastSeenAt)
}

// ListRunnerPage reads one page of the runner list.
func (r *Repo) ListRunnerPage(ctx context.Context, f domain.RunnerListFilter) ([]domain.Runner, error) {
	online, err := json.Marshal(nonNil(f.Online))
	if err != nil {
		return nil, err
	}
	rows, err := r.q.ListRunnerPage(ctx, orgsqlc.ListRunnerPageParams{
		OrgID: r.orgID, After: f.After, Q: strings.ToLower(f.Q), Status: f.Status,
		OnlineJson: string(online), Limit: int64(f.Limit),
	})
	if err != nil {
		return nil, err
	}
	return mapRows(rows, func(row orgsqlc.ListRunnerPageRow) (domain.Runner, error) {
		out, err := withConnection(row.Runner, row.LastCapabilities, row.LastSeenAt)
		out.TaskCount = int(row.TaskCount)
		out.QueuedCount = int(row.QueuedCount)
		return out, err
	})
}

// CountRunners counts the runners f matches, ignoring its cursor, up to limit.
func (r *Repo) CountRunners(ctx context.Context, f domain.RunnerListFilter, limit int) (int, error) {
	online, err := json.Marshal(nonNil(f.Online))
	if err != nil {
		return 0, err
	}
	n, err := r.q.CountRunners(ctx, orgsqlc.CountRunnersParams{
		OrgID: r.orgID, Q: strings.ToLower(f.Q), Status: f.Status,
		OnlineJson: string(online), Limit: int64(limit),
	})
	return int(n), err
}

// nonNil keeps a nil slice from marshalling as JSON null.
func nonNil(ids []string) []string {
	if ids == nil {
		return []string{}
	}
	return ids
}

// RunnerTaskCounts counts the runner's live tasks, the disabled ones and the
// ones whose newest run failed.
func (r *Repo) RunnerTaskCounts(ctx context.Context, runnerID string) (domain.RunnerTaskCounts, error) {
	row, err := r.q.RunnerTaskCounts(ctx, orgsqlc.RunnerTaskCountsParams{OrgID: r.orgID, RunnerID: runnerID})
	return domain.RunnerTaskCounts{Total: int(row.Total), Disabled: int(row.Disabled), Failing: int(row.Failing)}, err
}

// withConnection maps a runner row plus what its newest connection tells:
// the capabilities JSON it advertised and when it was last seen (0 = never
// connected). Shell is the StationDispatch probe: the daemon gates every
// Station-authored type behind station-dispatch and shell has no other
// precondition, so its availability is exactly that opt-in.
func withConnection(row orgsqlc.Runner, capsJSON string, lastSeenMs int64) (domain.Runner, error) {
	runner, err := toDomainRunner(row)
	if err != nil {
		return runner, err
	}
	if lastSeenMs != 0 {
		runner.LastSeenAt = nullableEpochMS(&lastSeenMs)
	}
	if capsJSON == "" {
		return runner, nil
	}
	var caps domain.RunnerCapabilities
	if json.Unmarshal([]byte(capsJSON), &caps) == nil {
		runner.StationDispatch = &caps.Shell.Available
		runner.Capabilities = &caps
	}
	return runner, nil
}

