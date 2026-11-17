package logsearch

import (
	"context"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	orgrepo "github.com/runwisp/station-backend/internal/db/org/repo"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/logindex"
	"github.com/runwisp/station-backend/internal/platform/metrics"
)

// Store is the org database as the org-wide search reads it.
type Store interface {
	// RunnerIDs lists every runner of the org.
	RunnerIDs(ctx context.Context, orgID string) ([]string, error)
	// Tasks returns the listed tasks that exist and are not trashed.
	Tasks(ctx context.Context, orgID string, ids []string) ([]domain.Task, error)
	// RunTasks resolves the listed runs to their task and runner in one
	// read. A run that is gone or soft-deleted is left out.
	RunTasks(ctx context.Context, orgID string, runIDs []string) (map[string]domain.RunTask, error)
	// LogIndex returns what a search of the stored-log index reads for the
	// runs that ended from fromDay through toDay (UTC days): the shards, and
	// the staged entries (one-entry shards).
	LogIndex(ctx context.Context, orgID string, fromDay, toDay time.Time) ([]logindex.Shard, [][]byte, error)
}

// Adapter is the production Store over the org tables.
type Adapter struct{ orgrepo.Opener }

// NewAdapter wires the Store to a per-org DB opener. reg may be nil.
func NewAdapter(opener core.OrgDBOpener, reg *metrics.Registry) *Adapter {
	return &Adapter{orgrepo.NewOpener(opener, reg)}
}

func (a *Adapter) RunnerIDs(ctx context.Context, orgID string) ([]string, error) {
	return withRepo(ctx, a, orgID, func(r *orgrepo.Repo) ([]string, error) { return r.RunnerIDs(ctx) })
}

func (a *Adapter) Tasks(ctx context.Context, orgID string, ids []string) ([]domain.Task, error) {
	return withRepo(ctx, a, orgID, func(r *orgrepo.Repo) ([]domain.Task, error) {
		return r.ListTaskPage(ctx, domain.TaskListFilter{Scope: &domain.TaskScope{TaskIDs: ids}, Limit: len(ids)})
	})
}

func (a *Adapter) RunTasks(ctx context.Context, orgID string, runIDs []string) (map[string]domain.RunTask, error) {
	return withRepo(ctx, a, orgID, func(r *orgrepo.Repo) (map[string]domain.RunTask, error) { return r.RunTasks(ctx, runIDs) })
}

func (a *Adapter) LogIndex(ctx context.Context, orgID string, fromDay, toDay time.Time) ([]logindex.Shard, [][]byte, error) {
	r, release, err := a.OpenRepo(ctx, orgID)
	if err != nil {
		return nil, nil, err
	}
	defer release()
	return r.LogIndexForSearch(ctx, fromDay, toDay)
}

func withRepo[T any](ctx context.Context, a *Adapter, orgID string, fn func(*orgrepo.Repo) (T, error)) (T, error) {
	r, release, err := a.OpenRepo(ctx, orgID)
	if err != nil {
		var zero T
		return zero, err
	}
	defer release()
	return fn(r)
}
